package service

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/giorey01/webuniversalbackup/internal/domain"
	"github.com/giorey01/webuniversalbackup/internal/jobs"
)

// LibraryStore keeps the records of plain storage.
type LibraryStore interface {
	LibraryFiles(ctx context.Context, userID, device string, paths []string) (map[string]domain.LibraryFile, error)
	AllLibraryFiles(ctx context.Context, userID, device string) ([]domain.LibraryFile, error)
	SaveLibraryFile(ctx context.Context, f domain.LibraryFile, old *domain.LibraryVersion) error
	LibraryDevices(ctx context.Context, userID string) ([]domain.LibraryDevice, error)
	LibraryVersions(ctx context.Context, userID, device, path string) ([]domain.LibraryVersion, error)
}

// metaDir holds the server's own files inside each device folder: the checksum
// manifest and the older versions. Uploaded paths may not start with it.
const metaDir = ".wub"

// Library is plain storage: files kept as they are, one folder per device, never
// deleted. When a file changes, its old copy moves to .wub/versions. Every device
// folder has .wub/MANIFEST.sha256, checkable with `sha256sum -c`.
type Library struct {
	store LibraryStore
	root  string
	log   *slog.Logger
}

func NewLibrary(store LibraryStore, root string, log *slog.Logger) *Library {
	return &Library{store: store, root: root, log: log}
}

func (l *Library) userDir(userID string) (string, error) {
	if !idRe.MatchString(userID) {
		return "", fmt.Errorf("invalid user id")
	}
	return filepath.Join(l.root, userID), nil
}

var errNoDevice = domain.NotFound("You have no files from a device with this name.")

func (l *Library) deviceDir(userID, device string) (string, error) {
	if err := validateDeviceDir(device); err != nil {
		return "", errNoDevice
	}
	dir, err := l.userDir(userID)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, device), nil
}

// validateDeviceDir checks that a device name is safe as a folder name.
func validateDeviceDir(name string) error {
	if name == "" || name == "." || name == ".." || strings.HasPrefix(name, ".") ||
		strings.ContainsAny(name, `/\`) || strings.ContainsRune(name, 0) {
		return domain.Invalid("invalid_device_name",
			`The device name cannot contain "/" or "\\" or start with a dot.`)
	}
	return nil
}

// --- plan (dry run from metadata, like rsync -n) ---

type PlanFile struct {
	Path       string
	Size       int64
	ModifiedAt time.Time
	SHA256     string // optional, hex: compares content instead of size and time
}

type PlanItem struct {
	Path   string
	Action string // domain.ActionNew, ActionChanged or ActionUnchanged
}

type PlanSummary struct {
	New, Changed, Unchanged int
	BytesToSend             int64
}

const maxPlanFiles = 100_000

// Plan tells, without changing anything, which files a backup to plain storage
// would add, replace (keeping the old copy) or skip. Like rsync's quick check, a
// file with the same size and modification time (to the second) counts as
// unchanged; with sha256 given, the content is compared instead.
func (l *Library) Plan(ctx context.Context, p domain.Principal, device string, files []PlanFile) ([]PlanItem, PlanSummary, error) {
	if err := validateDeviceDir(device); err != nil {
		return nil, PlanSummary{}, err
	}
	if len(files) > maxPlanFiles {
		return nil, PlanSummary{}, domain.TooLarge("too_many_files",
			fmt.Sprintf("Plan at most %d files per request.", maxPlanFiles))
	}
	paths := make([]string, len(files))
	for i, f := range files {
		if err := validateLibraryPath(f.Path); err != nil {
			return nil, PlanSummary{}, err
		}
		paths[i] = f.Path
	}
	known, err := l.store.LibraryFiles(ctx, p.User.ID, device, paths)
	if err != nil {
		return nil, PlanSummary{}, err
	}
	items := make([]PlanItem, len(files))
	var sum PlanSummary
	for i, f := range files {
		action := domain.ActionNew
		if k, ok := known[f.Path]; ok {
			action = domain.ActionChanged
			if f.SHA256 != "" {
				if strings.EqualFold(f.SHA256, k.SHA256) {
					action = domain.ActionUnchanged
				}
			} else if f.Size == k.Size && f.ModifiedAt.Truncate(time.Second).Equal(k.ModTime.Truncate(time.Second)) {
				action = domain.ActionUnchanged
			}
		}
		items[i] = PlanItem{Path: f.Path, Action: action}
		switch action {
		case domain.ActionNew:
			sum.New++
			sum.BytesToSend += f.Size
		case domain.ActionChanged:
			sum.Changed++
			sum.BytesToSend += f.Size
		default:
			sum.Unchanged++
		}
	}
	return items, sum, nil
}

func validateLibraryPath(p string) error {
	if err := ValidateUploadPath(p); err != nil {
		return err
	}
	if p == metaDir || strings.HasPrefix(p, metaDir+"/") {
		return domain.Invalid("invalid_path", `Paths starting with ".wub/" are reserved by the server.`)
	}
	return nil
}

// --- import (used by the upload backup job) ---

// ImportItem is one file of an import and what happened to it.
type ImportItem struct {
	Path   string `json:"path"`
	Action string `json:"action"`
}

type ImportResult struct {
	Items      []ImportItem
	Summary    PlanSummary
	Exclusions []domain.Exclusion
}

// Import moves complete staged files into the device folder. With dryRun it only
// hashes them and reports what it would do. Per-file problems become exclusions.
func (l *Library) Import(ctx context.Context, userID, device, stagingDir string, files []domain.UploadFile,
	dryRun bool, report func(done, total int, bytesDone, bytesTotal int64)) (ImportResult, error) {
	devDir, err := l.deviceDir(userID, device)
	if err != nil {
		return ImportResult{}, err
	}
	paths := make([]string, len(files))
	var bytesTotal int64
	for i, f := range files {
		paths[i] = f.Path
		bytesTotal += f.Size
	}
	known, err := l.store.LibraryFiles(ctx, userID, device, paths)
	if err != nil {
		return ImportResult{}, err
	}

	var res ImportResult
	var bytesDone int64
	for i, f := range files {
		if err := ctx.Err(); err != nil {
			return ImportResult{}, err
		}
		report(i, len(files), bytesDone, bytesTotal)
		bytesDone += f.Size
		if err := validateLibraryPath(f.Path); err != nil {
			res.Exclusions = append(res.Exclusions, domain.Exclusion{Item: "/" + f.Path, Reason: "reserved path"})
			continue
		}
		action, err := l.importOne(ctx, userID, device, devDir, stagingDir, f, known, dryRun)
		if err != nil {
			if ctx.Err() != nil {
				return ImportResult{}, ctx.Err()
			}
			res.Exclusions = append(res.Exclusions, domain.Exclusion{Item: "/" + f.Path, Reason: err.Error()})
			continue
		}
		res.Items = append(res.Items, ImportItem{Path: f.Path, Action: action})
		switch action {
		case domain.ActionNew:
			res.Summary.New++
			res.Summary.BytesToSend += f.Size
		case domain.ActionChanged:
			res.Summary.Changed++
			res.Summary.BytesToSend += f.Size
		default:
			res.Summary.Unchanged++
		}
	}
	report(len(files), len(files), bytesTotal, bytesTotal)
	if !dryRun && (res.Summary.New > 0 || res.Summary.Changed > 0) {
		if err := l.WriteManifest(context.WithoutCancel(ctx), userID, device); err != nil {
			return ImportResult{}, fmt.Errorf("write manifest: %w", err)
		}
	}
	return res, nil
}

func hashFile(ctx context.Context, name string) (string, int64, error) {
	f, err := os.Open(name)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, readerCtx{ctx, f})
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

// readerCtx stops long reads (hashing large videos) when the job is canceled.
type readerCtx struct {
	ctx context.Context
	r   io.Reader
}

func (r readerCtx) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(p)
}

func (l *Library) importOne(ctx context.Context, userID, device, devDir, stagingDir string, f domain.UploadFile,
	known map[string]domain.LibraryFile, dryRun bool) (string, error) {
	src := filepath.Join(stagingDir, filepath.FromSlash(f.Path))
	sum, size, err := hashFile(ctx, src)
	if err != nil {
		return "", fmt.Errorf("the uploaded copy cannot be read")
	}
	if size != f.Size {
		return "", fmt.Errorf("the uploaded copy is damaged (%d of %d bytes)", size, f.Size)
	}
	dst := filepath.Join(devDir, filepath.FromSlash(f.Path))

	// What is there now: the database record, or a file on disk the database does
	// not know (left by an interrupted import).
	existing, inDB := known[f.Path]
	onDisk, statErr := os.Stat(dst)
	switch {
	case statErr == nil && onDisk.IsDir():
		return "", fmt.Errorf("a folder with this name already exists")
	case statErr == nil && !inDB:
		diskSum, diskSize, err := hashFile(ctx, dst)
		if err != nil {
			return "", fmt.Errorf("the stored copy cannot be read")
		}
		existing = domain.LibraryFile{Path: f.Path, Size: diskSize, ModTime: onDisk.ModTime(), SHA256: diskSum}
		inDB = true
	case statErr != nil && !errors.Is(statErr, fs.ErrNotExist):
		// A parent is a file, or the disk has a problem.
		return "", fmt.Errorf("cannot be placed: a file exists where a folder is needed")
	case errors.Is(statErr, fs.ErrNotExist) && inDB:
		inDB = false // the record has no file behind it: store it again
	}

	mtime := time.Now().UTC()
	if f.ModifiedAt != nil {
		mtime = f.ModifiedAt.UTC()
	}
	rec := domain.LibraryFile{UserID: userID, Device: device, Path: f.Path, Size: size, ModTime: mtime, SHA256: sum}

	if inDB && existing.SHA256 == sum {
		if !dryRun && existing.UserID == "" { // found on disk only: record it
			if err := l.store.SaveLibraryFile(ctx, rec, nil); err != nil {
				return "", err
			}
		}
		return domain.ActionUnchanged, nil
	}
	action := domain.ActionNew
	if inDB {
		action = domain.ActionChanged
	}
	if dryRun {
		return action, nil
	}

	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return "", fmt.Errorf("cannot be placed: a file exists where a folder is needed")
	}
	var old *domain.LibraryVersion
	if action == domain.ActionChanged {
		stored := versionPath(f.Path, time.Now(), existing.SHA256)
		abs := filepath.Join(devDir, filepath.FromSlash(stored))
		if err := os.MkdirAll(filepath.Dir(abs), 0o700); err != nil {
			return "", err
		}
		if err := os.Rename(dst, abs); err != nil {
			return "", fmt.Errorf("cannot keep the previous copy: %v", err)
		}
		old = &domain.LibraryVersion{UserID: userID, Device: device, Path: f.Path, StoredPath: stored,
			Size: existing.Size, ModTime: existing.ModTime, SHA256: existing.SHA256}
	}
	if err := os.Rename(src, dst); err != nil {
		return "", fmt.Errorf("cannot be stored: %v", err)
	}
	if err := l.store.SaveLibraryFile(context.WithoutCancel(ctx), rec, old); err != nil {
		return "", err
	}
	return action, nil
}

// versionPath is where an older copy of p goes, inside the device folder:
// .wub/versions/<p without extension>.<time>.<hash prefix><extension>.
func versionPath(p string, at time.Time, sum string) string {
	ext := path.Ext(p)
	base := strings.TrimSuffix(p, ext)
	return path.Join(metaDir, "versions", fmt.Sprintf("%s.%s.%s%s", base, at.UTC().Format("20060102T150405Z"), sum[:12], ext))
}

// WriteManifest rewrites .wub/MANIFEST.sha256 of a device in `sha256sum` format,
// so `cd <device> && sha256sum -c .wub/MANIFEST.sha256` verifies every file.
func (l *Library) WriteManifest(ctx context.Context, userID, device string) error {
	devDir, err := l.deviceDir(userID, device)
	if err != nil {
		return err
	}
	files, err := l.store.AllLibraryFiles(ctx, userID, device)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(devDir, metaDir), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Join(devDir, metaDir), ".manifest-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	for _, f := range files {
		if _, err := fmt.Fprintf(tmp, "%s  %s\n", f.SHA256, f.Path); err != nil {
			tmp.Close()
			return err
		}
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), filepath.Join(devDir, metaDir, "MANIFEST.sha256"))
}

// --- browse and download ---

func (l *Library) Devices(ctx context.Context, p domain.Principal) ([]domain.LibraryDevice, error) {
	return l.store.LibraryDevices(ctx, p.User.ID)
}

// resolve turns a device and an absolute path inside it into a path on disk.
func (l *Library) resolve(p domain.Principal, device, rel string) (string, string, error) {
	devDir, err := l.deviceDir(p.User.ID, device)
	if err != nil {
		return "", "", err
	}
	clean, err := cleanPath(rel)
	if err != nil {
		return "", "", err
	}
	if clean == "/"+metaDir || strings.HasPrefix(clean, "/"+metaDir+"/") {
		return "", "", domain.NotFound("There is no file or folder at this path.")
	}
	return filepath.Join(devDir, filepath.FromSlash(clean)), clean, nil
}

var errNoPath = domain.NotFound("There is no file or folder at this path.")

// Browse lists a folder of a device, folders first. The server's .wub folder is hidden.
func (l *Library) Browse(ctx context.Context, p domain.Principal, device, rel string) (domain.Entry, []domain.Entry, error) {
	abs, clean, err := l.resolve(p, device, rel)
	if err != nil {
		return domain.Entry{}, nil, err
	}
	st, err := os.Stat(abs)
	if err != nil {
		return domain.Entry{}, nil, errNoPath
	}
	self := entryFor(clean, st)
	if !st.IsDir() {
		return self, nil, nil
	}
	list, err := os.ReadDir(abs)
	if err != nil {
		return domain.Entry{}, nil, err
	}
	out := make([]domain.Entry, 0, len(list))
	for _, d := range list {
		if clean == "/" && d.Name() == metaDir {
			continue
		}
		info, err := d.Info()
		if err != nil {
			continue
		}
		out = append(out, entryFor(path.Join(clean, d.Name()), info))
	}
	sort.Slice(out, func(i, j int) bool {
		if (out[i].Type == "dir") != (out[j].Type == "dir") {
			return out[i].Type == "dir"
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return self, out, nil
}

func entryFor(p string, st fs.FileInfo) domain.Entry {
	t := "file"
	if st.IsDir() {
		t = "dir"
	} else if !st.Mode().IsRegular() {
		t = "other"
	}
	return domain.Entry{Name: path.Base(p), Type: t, Path: p, Size: st.Size(), ModTime: st.ModTime()}
}

// LibraryDownload is a file to serve (with range requests) or a folder to zip.
type LibraryDownload struct {
	Entry domain.Entry
	// File is set for files; the caller closes it.
	File *os.File
	// Zip writes the folder as a zip archive; set for folders.
	Zip func(w io.Writer) error
}

func (l *Library) Download(ctx context.Context, p domain.Principal, device, rel string) (LibraryDownload, error) {
	abs, clean, err := l.resolve(p, device, rel)
	if err != nil {
		return LibraryDownload{}, err
	}
	st, err := os.Stat(abs)
	if err != nil {
		return LibraryDownload{}, errNoPath
	}
	entry := entryFor(clean, st)
	if clean == "/" {
		entry.Name = device
	}
	if st.Mode().IsRegular() {
		f, err := os.Open(abs)
		if err != nil {
			return LibraryDownload{}, err
		}
		return LibraryDownload{Entry: entry, File: f}, nil
	}
	if !st.IsDir() {
		return LibraryDownload{}, domain.Invalid("not_downloadable", "Only files and folders can be downloaded.")
	}
	return LibraryDownload{Entry: entry, Zip: func(w io.Writer) error {
		return zipDir(ctx, abs, entry.Name, clean == "/", w)
	}}, nil
}

// zipDir streams dir as a zip whose entries start with prefix/. Files are stored
// without compression: photos and videos are already compressed.
func zipDir(ctx context.Context, dir, prefix string, skipMeta bool, w io.Writer) error {
	zw := zip.NewWriter(w)
	err := filepath.WalkDir(dir, func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		rel, _ := filepath.Rel(dir, name)
		if skipMeta && (rel == metaDir || strings.HasPrefix(rel, metaDir+string(filepath.Separator))) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		hdr, err := zip.FileInfoHeader(info)
		if err != nil {
			return err
		}
		hdr.Name = path.Join(prefix, filepath.ToSlash(rel))
		hdr.Method = zip.Store
		fw, err := zw.CreateHeader(hdr)
		if err != nil {
			return err
		}
		f, err := os.Open(name)
		if err != nil {
			return err
		}
		defer f.Close()
		_, err = io.Copy(fw, f)
		return err
	})
	if err != nil {
		return err
	}
	return zw.Close()
}

// RemoveUserData deletes the user's plain storage (UserDataRemover).
func (l *Library) RemoveUserData(_ context.Context, userID string) error {
	dir, err := l.userDir(userID)
	if err != nil {
		return err
	}
	return os.RemoveAll(dir)
}

// --- verify ---

// LibraryVerifyJob re-reads every file of the user's plain storage and compares it
// with its recorded checksum. Missing or changed files are reported as exclusions.
type LibraryVerifyJob struct {
	Library *Library
}

func (j LibraryVerifyJob) ValidateParams(json.RawMessage) error { return nil }

func (j LibraryVerifyJob) Run(ctx context.Context, run jobs.Run) (jobs.Outcome, error) {
	l := j.Library
	userID := run.Job.UserID
	devices, err := l.store.LibraryDevices(ctx, userID)
	if err != nil {
		return jobs.Outcome{}, err
	}
	var all []domain.LibraryFile
	var total int64
	for _, d := range devices {
		files, err := l.store.AllLibraryFiles(ctx, userID, d.Name)
		if err != nil {
			return jobs.Outcome{}, err
		}
		all = append(all, files...)
		total += d.Bytes
	}
	var problems []domain.Exclusion
	var done int64
	for i, f := range all {
		run.Report(jobs.Progress{Phase: "verifying", Done: int64(i), Total: int64(len(all)), Unit: "files",
			BytesDone: done, BytesTotal: total})
		devDir, err := l.deviceDir(userID, f.Device)
		if err != nil {
			return jobs.Outcome{}, err
		}
		sum, _, err := hashFile(ctx, filepath.Join(devDir, filepath.FromSlash(f.Path)))
		item := "/" + f.Device + "/" + f.Path
		switch {
		case ctx.Err() != nil:
			return jobs.Outcome{}, ctx.Err()
		case err != nil:
			problems = append(problems, domain.Exclusion{Item: item, Reason: "missing or unreadable"})
		case sum != f.SHA256:
			problems = append(problems, domain.Exclusion{Item: item, Reason: "content differs from the recorded checksum"})
		}
		done += f.Size
	}
	run.Report(jobs.Progress{Phase: "done", Done: int64(len(all)), Total: int64(len(all)), Unit: "files",
		BytesDone: total, BytesTotal: total})
	return jobs.Outcome{
		Result:     map[string]any{"checked": len(all), "ok": len(all) - len(problems)},
		Exclusions: problems,
	}, nil
}
