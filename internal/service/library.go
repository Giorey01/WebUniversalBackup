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
	"slices"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/giorey01/webuniversalbackup/internal/domain"
	"github.com/giorey01/webuniversalbackup/internal/jobs"
)

// LibraryStore keeps the records of plain storage.
type LibraryStore interface {
	LibraryFiles(ctx context.Context, userID, device string, paths []string) (map[string]domain.LibraryFile, error)
	AllLibraryFiles(ctx context.Context, userID, device string) ([]domain.LibraryFile, error)
	SaveLibraryFile(ctx context.Context, f domain.LibraryFile, old *domain.LibraryVersion) error
	BeginLibraryImport(ctx context.Context, op domain.LibraryPending) error
	PendingLibraryImports(ctx context.Context, userID, device string) ([]domain.LibraryPending, error)
	DropLibraryImport(ctx context.Context, userID, device, path string) error
	LibraryDevices(ctx context.Context, userID string) ([]domain.LibraryDevice, error)
	SetLibraryTakenAt(ctx context.Context, userID, device, path, sha string, taken time.Time) error
	LibraryVersions(ctx context.Context, userID, device, path string) ([]domain.LibraryVersion, error)
	AllLibraryVersions(ctx context.Context, userID, device string) ([]domain.LibraryVersion, error)
	DeleteLibraryFiles(ctx context.Context, userID, device string, paths []string) error
	DeleteLibraryDevice(ctx context.Context, userID, device string) error
}

// metaDir holds the server's own files inside each device folder: the checksum
// manifest and the older versions. Uploaded paths may not start with it.
const metaDir = ".wub"

// Library is plain storage: files kept as they are, one folder per device, never
// deleted unless the user asks (Remove, RemoveDevice). When a file changes, its old copy moves to .wub/versions. Every device
// folder has .wub/MANIFEST.sha256, checkable with `sha256sum -c`.
//
// Storing a file never relies on rename across filesystems (the library may be
// on another disk than the staging area) and never loses the only copy:
//
//  1. copy the staged file to .wub/tmp in the device folder, hashing it, and fsync;
//  2. record the import in library_pending;
//  3. keep the previous copy at its version path (hard link, or copy);
//  4. rename the new copy over the file (atomic: same folder tree, same disk);
//  5. record the file (and version) and clear library_pending in one transaction.
//
// Recover finishes or undoes imports interrupted between 2 and 5. The staged
// file is deleted only after the whole upload is recorded as done.
type Library struct {
	store   LibraryStore
	root    string
	log     *slog.Logger
	devices keyedMutex // one import or recovery at a time per user and device

	watcher LibraryWatcher // nil: nobody is told about changes
	users   LibraryUsers   // nil: folders are named after user ids
	folders sync.Map       // user id → folder name
	rename  sync.Mutex     // folder renames and creations
}

// LibraryWatcher hears about changes to plain copies (thumbnails follow them).
// device is "" when a whole user's storage was removed.
type LibraryWatcher interface {
	LibraryChanged(userID, device string)
	LibraryRemoved(userID, device string)
}

// SetWatcher tells w about every change.
func (l *Library) SetWatcher(w LibraryWatcher) { l.watcher = w }

// LibraryUsers finds a user's email, which names their folder.
type LibraryUsers interface {
	UserByID(ctx context.Context, id string) (domain.User, error)
}

// SetUsers names user folders after emails (giulia@example.com/Pixel 8/…)
// instead of ids. Folders still named after the id are renamed when first used.
func (l *Library) SetUsers(u LibraryUsers) { l.users = u }

// ownerFile, in each user folder, holds the id of the user it belongs to.
const ownerFile = ".wub-owner"

func NewLibrary(store LibraryStore, root string, log *slog.Logger) *Library {
	return &Library{store: store, root: root, log: log}
}

func (l *Library) userDir(ctx context.Context, userID string) (string, error) {
	if !idRe.MatchString(userID) {
		return "", fmt.Errorf("invalid user id")
	}
	if name, ok := l.folders.Load(userID); ok {
		return filepath.Join(l.root, name.(string)), nil
	}
	idDir := filepath.Join(l.root, userID)
	if l.users == nil {
		return idDir, nil
	}
	u, err := l.users.UserByID(ctx, userID)
	if err != nil {
		return "", fmt.Errorf("find the user's folder: %w", err)
	}
	l.rename.Lock()
	defer l.rename.Unlock()
	name := userFolderName(u.Email)
	if owner := readOwner(filepath.Join(l.root, name)); owner != "" && owner != userID {
		name += "-" + userID[:8] // two emails that make the same folder name
	}
	dir := filepath.Join(l.root, name)
	if _, err := os.Stat(idDir); err == nil {
		if _, err := os.Stat(dir); errors.Is(err, fs.ErrNotExist) {
			if err := os.Rename(idDir, dir); err != nil {
				return "", fmt.Errorf("rename the user's folder: %w", err)
			}
			l.log.Info("user folder renamed after the email", "user_id", userID)
		} else {
			// Both exist: keep using the old one rather than mix two folders.
			l.log.Warn("user folder not renamed: a folder with the new name exists", "user_id", userID)
			l.folders.Store(userID, userID)
			return idDir, nil
		}
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	if readOwner(dir) == "" {
		if err := os.WriteFile(filepath.Join(dir, ownerFile), []byte(userID+"\n"), 0o600); err != nil {
			return "", err
		}
	}
	l.folders.Store(userID, name)
	return dir, nil
}

// userFolderName makes an email safe as a folder name.
func userFolderName(email string) string {
	name := strings.Map(func(r rune) rune {
		if r == '/' || r == '\\' || r == 0 || r < 0x20 {
			return '_'
		}
		return r
	}, email)
	if name == "" || strings.HasPrefix(name, ".") {
		name = "_" + name
	}
	return name
}

func readOwner(dir string) string {
	b, err := os.ReadFile(filepath.Join(dir, ownerFile))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// UserFolder is the user's folder of plain copies on the server's disk.
func (l *Library) UserFolder(ctx context.Context, userID string) (string, error) {
	return l.userDir(ctx, userID)
}

// MigrateUserFolders renames the folders still named after user ids.
func (l *Library) MigrateUserFolders(ctx context.Context, userIDs []string) {
	for _, id := range userIDs {
		if _, err := os.Stat(filepath.Join(l.root, id)); err != nil {
			continue
		}
		if _, err := l.userDir(ctx, id); err != nil {
			l.log.Error("rename user folder", "user_id", id, "err", err)
		}
	}
}

var errNoDevice = domain.NotFound("You have no files from a device with this name.")

func (l *Library) deviceDir(ctx context.Context, userID, device string) (string, error) {
	if err := validateDeviceDir(device); err != nil {
		return "", errNoDevice
	}
	dir, err := l.userDir(ctx, userID)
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
	dryRun bool, report func(done, total int, bytesDone, bytesTotal int64, current string)) (ImportResult, error) {
	devDir, err := l.deviceDir(ctx, userID, device)
	if err != nil {
		return ImportResult{}, err
	}
	unlock := l.devices.Lock(userID + "/" + device)
	defer unlock()
	if !dryRun {
		if err := l.recoverDevice(ctx, userID, device); err != nil {
			return ImportResult{}, fmt.Errorf("recover interrupted imports: %w", err)
		}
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
		report(i, len(files), bytesDone, bytesTotal, f.Path)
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
			res.Exclusions = append(res.Exclusions, domain.Exclusion{Item: "/" + f.Path, Reason: jobs.PublicMessage(err)})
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
	report(len(files), len(files), bytesTotal, bytesTotal, "")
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
	// 1. The new copy, next to its destination's folder tree and on its disk.
	tmpRel, err := l.copyIn(ctx, devDir, src, sum, mtime)
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", err
	}
	op := domain.LibraryPending{UserID: userID, Device: device, Path: f.Path, Size: size, ModTime: mtime,
		SHA256: sum, TempPath: tmpRel}
	var old *domain.LibraryVersion
	if action == domain.ActionChanged {
		op.VersionPath = l.freeVersionPath(devDir, f.Path, existing.SHA256)
		op.OldSize, op.OldModTime, op.OldSHA256 = existing.Size, existing.ModTime, existing.SHA256
		old = &domain.LibraryVersion{UserID: userID, Device: device, Path: f.Path, StoredPath: op.VersionPath,
			Size: existing.Size, ModTime: existing.ModTime, SHA256: existing.SHA256}
	}
	// 2. From here on, a crash is repaired by Recover.
	bg := context.WithoutCancel(ctx)
	if err := l.store.BeginLibraryImport(bg, op); err != nil {
		_ = os.Remove(filepath.Join(devDir, filepath.FromSlash(tmpRel)))
		return "", err
	}
	fail := func(err error) (string, error) {
		// Undo what can be undone now; Recover handles the rest after a crash.
		if rerr := l.recoverOne(bg, devDir, op); rerr != nil {
			l.log.Error("undo library import", "user_id", userID, "err", rerr)
		}
		return "", err
	}
	// 3. Keep the previous copy before anything replaces it.
	if old != nil {
		if err := keepCopy(filepath.Join(devDir, filepath.FromSlash(op.VersionPath)), dst); err != nil {
			return fail(fmt.Errorf("cannot keep the previous copy"))
		}
	}
	// 4. Atomic replace on the same disk.
	if err := os.Rename(filepath.Join(devDir, filepath.FromSlash(tmpRel)), dst); err != nil {
		return fail(fmt.Errorf("cannot be stored"))
	}
	syncDir(filepath.Dir(dst))
	// 5. Record the result.
	if err := l.store.SaveLibraryFile(bg, rec, old); err != nil {
		// The file is in place and library_pending says so: Recover records it.
		return "", err
	}
	return action, nil
}

const tmpDir = metaDir + "/tmp"

// copyIn copies src into the device's .wub/tmp, checks it against sum, applies
// mtime and syncs it to disk. It returns the copy's path relative to devDir.
func (l *Library) copyIn(ctx context.Context, devDir, src, sum string, mtime time.Time) (string, error) {
	dir := filepath.Join(devDir, filepath.FromSlash(tmpDir))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("cannot prepare the device folder")
	}
	in, err := os.Open(src)
	if err != nil {
		return "", fmt.Errorf("the uploaded copy cannot be read")
	}
	defer in.Close()
	out, err := os.CreateTemp(dir, "import-*")
	if err != nil {
		return "", fmt.Errorf("cannot write to the library: %s", diskReason(err))
	}
	name := out.Name()
	h := sha256.New()
	_, err = io.Copy(io.MultiWriter(out, h), readerCtx{ctx, in})
	if err == nil {
		err = out.Sync()
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err == nil && hex.EncodeToString(h.Sum(nil)) != sum {
		err = errors.New("the copy differs from the uploaded file")
	}
	if err == nil {
		err = os.Chtimes(name, mtime, mtime)
	}
	if err != nil {
		os.Remove(name)
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", fmt.Errorf("cannot write to the library: %s", diskReason(err))
	}
	rel, _ := filepath.Rel(devDir, name)
	return filepath.ToSlash(rel), nil
}

// diskReason gives a short, file-name-free reason for a write error.
func diskReason(err error) string {
	switch {
	case errors.Is(err, syscall.ENOSPC):
		return "the disk is full"
	case errors.Is(err, fs.ErrPermission):
		return "permission denied"
	default:
		var e *fs.PathError
		if errors.As(err, &e) {
			return e.Err.Error()
		}
		return err.Error()
	}
}

// keepCopy makes dst's current content available at ver: a hard link when the
// filesystem allows it (no extra space), otherwise a synced copy.
func keepCopy(ver, dst string) error {
	if err := os.MkdirAll(filepath.Dir(ver), 0o700); err != nil {
		return err
	}
	if err := os.Link(dst, ver); err == nil {
		syncDir(filepath.Dir(ver))
		return nil
	}
	in, err := os.Open(dst)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := ver + ".partial"
	out, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if err == nil {
		err = out.Sync()
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if st, serr := in.Stat(); err == nil && serr == nil {
		_ = os.Chtimes(tmp, st.ModTime(), st.ModTime())
	}
	if err == nil {
		err = os.Rename(tmp, ver)
	}
	if err != nil {
		os.Remove(tmp)
		return err
	}
	syncDir(filepath.Dir(ver))
	return nil
}

// syncDir makes a rename in dir durable. Errors are ignored: some filesystems
// cannot sync directories, and the data itself is already synced.
func syncDir(dir string) {
	if d, err := os.Open(dir); err == nil {
		_ = d.Sync()
		d.Close()
	}
}

// freeVersionPath picks a version path for p that is not taken yet.
func (l *Library) freeVersionPath(devDir, p, oldSum string) string {
	at := time.Now()
	for i := 0; ; i++ {
		v := versionPath(p, at, oldSum)
		if i > 0 {
			ext := path.Ext(v)
			v = fmt.Sprintf("%s-%d%s", strings.TrimSuffix(v, ext), i, ext)
		}
		if _, err := os.Lstat(filepath.Join(devDir, filepath.FromSlash(v))); errors.Is(err, fs.ErrNotExist) {
			return v
		}
	}
}

// Recover finishes or undoes every plain storage import a crash interrupted.
// Call it at startup; imports also recover their own device first.
func (l *Library) Recover(ctx context.Context) error {
	ops, err := l.store.PendingLibraryImports(ctx, "", "")
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, op := range ops {
		key := op.UserID + "/" + op.Device
		if seen[key] {
			continue
		}
		seen[key] = true
		unlock := l.devices.Lock(key)
		err := l.recoverDevice(ctx, op.UserID, op.Device)
		unlock()
		if err != nil {
			return err
		}
	}
	return nil
}

// recoverDevice resolves the pending imports of one device. Hold its lock.
func (l *Library) recoverDevice(ctx context.Context, userID, device string) error {
	ops, err := l.store.PendingLibraryImports(ctx, userID, device)
	if err != nil || len(ops) == 0 {
		return err
	}
	devDir, err := l.deviceDir(ctx, userID, device)
	if err != nil {
		return err
	}
	for _, op := range ops {
		if err := l.recoverOne(ctx, devDir, op); err != nil {
			return err
		}
	}
	l.log.Warn("recovered interrupted library imports", "user_id", userID, "count", len(ops))
	return l.WriteManifest(ctx, userID, device)
}

// recoverOne looks at the files to tell how far an import got:
//   - the file at its path has the new checksum: the rename happened, so record
//     the result (with the version, if its copy exists);
//   - otherwise the rename did not happen: the file still holds the old content,
//     so drop the new copy and any version copy made of it, and forget the import.
func (l *Library) recoverOne(ctx context.Context, devDir string, op domain.LibraryPending) error {
	dst := filepath.Join(devDir, filepath.FromSlash(op.Path))
	tmp := filepath.Join(devDir, filepath.FromSlash(op.TempPath))
	ver := ""
	if op.VersionPath != "" {
		ver = filepath.Join(devDir, filepath.FromSlash(op.VersionPath))
	}
	if sum, _, err := hashFile(ctx, dst); err == nil && sum == op.SHA256 {
		var old *domain.LibraryVersion
		if ver != "" {
			if vsum, _, err := hashFile(ctx, ver); err == nil && vsum == op.OldSHA256 {
				old = &domain.LibraryVersion{UserID: op.UserID, Device: op.Device, Path: op.Path, StoredPath: op.VersionPath,
					Size: op.OldSize, ModTime: op.OldModTime, SHA256: op.OldSHA256}
			}
		}
		_ = os.Remove(tmp)
		return l.store.SaveLibraryFile(ctx, domain.LibraryFile{UserID: op.UserID, Device: op.Device, Path: op.Path,
			Size: op.Size, ModTime: op.ModTime, SHA256: op.SHA256}, old)
	} else if ctx.Err() != nil {
		return ctx.Err()
	}
	_ = os.Remove(tmp)
	if ver != "" {
		// Remove the version copy only while the file still holds that content,
		// so the old data always exists in at least one place.
		if sum, _, err := hashFile(ctx, dst); err == nil && sum == op.OldSHA256 {
			_ = os.Remove(ver)
		}
	}
	return l.store.DropLibraryImport(ctx, op.UserID, op.Device, op.Path)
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
	devDir, err := l.deviceDir(ctx, userID, device)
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
	if l.watcher != nil {
		l.watcher.LibraryChanged(userID, device)
	}
	return os.Rename(tmp.Name(), filepath.Join(devDir, metaDir, "MANIFEST.sha256"))
}

// --- browse and download ---

func (l *Library) Devices(ctx context.Context, p domain.Principal) ([]domain.LibraryDevice, error) {
	return l.store.LibraryDevices(ctx, p.User.ID)
}

// resolve turns a device and an absolute path inside it into a path on disk.
func (l *Library) resolve(ctx context.Context, p domain.Principal, device, rel string) (string, string, error) {
	devDir, err := l.deviceDir(ctx, p.User.ID, device)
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
	abs, clean, err := l.resolve(ctx, p, device, rel)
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
	abs, clean, err := l.resolve(ctx, p, device, rel)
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
// The user is already gone from the database: the folder is found by its owner file.
func (l *Library) RemoveUserData(_ context.Context, userID string) error {
	if !idRe.MatchString(userID) {
		return fmt.Errorf("invalid user id")
	}
	if l.watcher != nil {
		l.watcher.LibraryRemoved(userID, "")
	}
	l.rename.Lock()
	defer l.rename.Unlock()
	l.folders.Delete(userID)
	if err := os.RemoveAll(filepath.Join(l.root, userID)); err != nil {
		return err
	}
	entries, err := os.ReadDir(l.root)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	for _, e := range entries {
		if dir := filepath.Join(l.root, e.Name()); e.IsDir() && readOwner(dir) == userID {
			if err := os.RemoveAll(dir); err != nil {
				return err
			}
		}
	}
	return nil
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
		devDir, err := l.deviceDir(ctx, userID, f.Device)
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

// --- flat file list and selections (archive view) ---

// FileQuery filters a device's plain files. Query matches the path, case-insensitively.
type FileQuery struct {
	Query    string
	Category string // one of domain.Categories, or empty for all
	Offset   int
	Limit    int // default 100, at most 1000
}

// Files lists a device's plain files, newest first, with the total that match.
func (l *Library) Files(ctx context.Context, p domain.Principal, device string, q FileQuery) ([]domain.LibraryFile, int, error) {
	if err := validateDeviceDir(device); err != nil {
		return nil, 0, errNoDevice
	}
	if q.Category != "" && !slices.Contains(domain.Categories, q.Category) {
		return nil, 0, domain.Invalid("invalid_category", "The category must be media, chats, documents or other.")
	}
	if q.Limit <= 0 {
		q.Limit = 100
	}
	q.Limit = min(q.Limit, 1000)
	q.Offset = max(q.Offset, 0)
	all, err := l.store.AllLibraryFiles(ctx, p.User.ID, device)
	if err != nil {
		return nil, 0, err
	}
	needle := strings.ToLower(strings.TrimSpace(q.Query))
	match := all[:0:0]
	for _, f := range all {
		if q.Category != "" && domain.CategoryOf(f.Path) != q.Category {
			continue
		}
		if needle != "" && !strings.Contains(strings.ToLower(f.Path), needle) {
			continue
		}
		match = append(match, f)
	}
	sort.SliceStable(match, func(i, j int) bool { return match[i].UpdatedAt.After(match[j].UpdatedAt) })
	total := len(match)
	if q.Offset >= total {
		return []domain.LibraryFile{}, total, nil
	}
	return match[q.Offset:min(q.Offset+q.Limit, total)], total, nil
}

const maxSelection = 10_000

// DownloadSelection zips chosen files of a device. Paths are relative, as Files
// returns them; ones that are not recorded files of the device are refused.
func (l *Library) DownloadSelection(ctx context.Context, p domain.Principal, device string, paths []string) (LibraryDownload, error) {
	devDir, err := l.deviceDir(ctx, p.User.ID, device)
	if err != nil {
		return LibraryDownload{}, err
	}
	if len(paths) == 0 || len(paths) > maxSelection {
		return LibraryDownload{}, domain.Invalid("invalid_selection", fmt.Sprintf("Select between 1 and %d files.", maxSelection))
	}
	for _, fp := range paths {
		if err := validateLibraryPath(fp); err != nil {
			return LibraryDownload{}, err
		}
	}
	known, err := l.store.LibraryFiles(ctx, p.User.ID, device, paths)
	if err != nil {
		return LibraryDownload{}, err
	}
	if len(known) != len(dedupe(paths)) {
		return LibraryDownload{}, domain.NotFound("Some selected files are not in this device's backup.")
	}
	sel := dedupe(paths)
	sort.Strings(sel)
	return LibraryDownload{Entry: domain.Entry{Name: device, Type: "dir", Path: "/"}, Zip: func(w io.Writer) error {
		zw := zip.NewWriter(w)
		for _, fp := range sel {
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := addToZip(zw, filepath.Join(devDir, filepath.FromSlash(fp)), path.Join(device, fp)); err != nil {
				return err
			}
		}
		return zw.Close()
	}}, nil
}

func dedupe(s []string) []string {
	seen := make(map[string]bool, len(s))
	out := s[:0:0]
	for _, v := range s {
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}

func addToZip(zw *zip.Writer, name, entry string) error {
	f, err := os.Open(name)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return nil
	}
	hdr, err := zip.FileInfoHeader(info)
	if err != nil {
		return err
	}
	hdr.Name, hdr.Method = entry, zip.Store
	fw, err := zw.CreateHeader(hdr)
	if err != nil {
		return err
	}
	_, err = io.Copy(fw, f)
	return err
}

// --- delete ---

// RemoveResult is what a deletion freed.
type RemoveResult struct {
	Files int
	Bytes int64
}

const maxRemovePaths = 10_000

// Remove deletes files and folders of a device's plain copy, with the older
// versions kept of each file. Paths are relative to the device folder; a folder
// removes everything under it. Only the user asks for this: the server never
// deletes plain files by itself.
func (l *Library) Remove(ctx context.Context, p domain.Principal, device string, paths []string) (RemoveResult, error) {
	devDir, err := l.deviceDir(ctx, p.User.ID, device)
	if err != nil {
		return RemoveResult{}, err
	}
	if len(paths) == 0 {
		return RemoveResult{}, domain.Invalid("no_paths", "Choose at least one file or folder to delete.")
	}
	if len(paths) > maxRemovePaths {
		return RemoveResult{}, domain.TooLarge("too_many_files", fmt.Sprintf("Delete at most %d paths at once.", maxRemovePaths))
	}
	want := make([]string, 0, len(paths))
	for _, raw := range paths {
		clean, err := cleanPath(raw)
		if err != nil {
			return RemoveResult{}, err
		}
		rel := strings.TrimPrefix(clean, "/")
		if rel == "" || rel == metaDir || strings.HasPrefix(rel, metaDir+"/") {
			return RemoveResult{}, domain.Invalid("invalid_path", "This path cannot be deleted; to delete the whole copy, delete the device's backups.")
		}
		want = append(want, rel)
	}
	unlock := l.devices.Lock(p.User.ID + "/" + device)
	defer unlock()

	files, err := l.store.AllLibraryFiles(ctx, p.User.ID, device)
	if err != nil {
		return RemoveResult{}, err
	}
	if len(files) == 0 {
		return RemoveResult{}, errNoDevice
	}
	versions, err := l.store.AllLibraryVersions(ctx, p.User.ID, device)
	if err != nil {
		return RemoveResult{}, err
	}
	under := func(fp string) bool {
		for _, w := range want {
			if fp == w || strings.HasPrefix(fp, w+"/") {
				return true
			}
		}
		return false
	}
	var res RemoveResult
	var gone []string
	for _, f := range files {
		if !under(f.Path) {
			continue
		}
		gone = append(gone, f.Path)
		res.Files++
		res.Bytes += f.Size
	}
	if len(gone) == 0 {
		return RemoveResult{}, errNoPath
	}
	// Records first: a file left on disk by a failure below is only an orphan,
	// never a record pointing at nothing.
	if err := l.store.DeleteLibraryFiles(ctx, p.User.ID, device, gone); err != nil {
		return RemoveResult{}, err
	}
	ctx = context.WithoutCancel(ctx)
	for _, v := range versions {
		if under(v.Path) {
			l.removeQuiet(devDir, v.StoredPath)
		}
	}
	for _, w := range want {
		l.removeQuiet(devDir, w)
	}
	removeEmptyDirs(devDir)
	if err := l.WriteManifest(ctx, p.User.ID, device); err != nil {
		return res, fmt.Errorf("write manifest: %w", err)
	}
	return res, nil
}

// removeQuiet deletes a file or folder inside devDir; failures are logged without the name.
func (l *Library) removeQuiet(devDir, rel string) {
	if err := os.RemoveAll(filepath.Join(devDir, filepath.FromSlash(rel))); err != nil {
		l.log.Warn("delete plain file", "err", diskReason(err))
	}
}

// removeEmptyDirs drops folders left empty under dir (not dir itself, nor .wub).
func removeEmptyDirs(dir string) {
	var dirs []string
	_ = filepath.WalkDir(dir, func(name string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() && name != dir {
			if d.Name() == metaDir && filepath.Dir(name) == dir {
				return filepath.SkipDir
			}
			dirs = append(dirs, name)
		}
		return nil
	})
	for i := len(dirs) - 1; i >= 0; i-- { // deepest first
		_ = os.Remove(dirs[i]) // fails, as wanted, when not empty
	}
}

// RemoveDevice deletes a device's whole plain copy: files, versions and checksums.
func (l *Library) RemoveDevice(ctx context.Context, userID, device string) (RemoveResult, error) {
	devDir, err := l.deviceDir(ctx, userID, device)
	if err != nil {
		return RemoveResult{}, err
	}
	unlock := l.devices.Lock(userID + "/" + device)
	defer unlock()
	files, err := l.store.AllLibraryFiles(ctx, userID, device)
	if err != nil {
		return RemoveResult{}, err
	}
	var res RemoveResult
	for _, f := range files {
		res.Files++
		res.Bytes += f.Size
	}
	if err := l.store.DeleteLibraryDevice(ctx, userID, device); err != nil {
		return RemoveResult{}, err
	}
	if l.watcher != nil {
		l.watcher.LibraryRemoved(userID, device)
	}
	if err := os.RemoveAll(devDir); err != nil {
		return res, fmt.Errorf("delete the device folder: %s", diskReason(err))
	}
	return res, nil
}

// --- files written by another tool (cloud copies) ---

// SyncResult is what Sync found after the tool ran.
type SyncResult struct {
	New, Changed, Unchanged int
	Bytes                   int64 // of new and changed files
	Exclusions              []domain.Exclusion
}

// Sync lets fill write files straight into a device folder (rclone copying a
// cloud account: no second copy on disk), under the device lock, then records
// what fill added or changed. fill must move the previous copy of a file it
// replaces to versionsRel/<path> (rclone --backup-dir), so nothing is lost; those
// copies are recorded as versions. versionsRel is relative to the device folder.
func (l *Library) Sync(ctx context.Context, userID, device string,
	fill func(devDir, versionsRel string) error, report func(done int)) (SyncResult, error) {
	devDir, err := l.deviceDir(ctx, userID, device)
	if err != nil {
		return SyncResult{}, err
	}
	unlock := l.devices.Lock(userID + "/" + device)
	defer unlock()
	if err := l.recoverDevice(ctx, userID, device); err != nil {
		return SyncResult{}, fmt.Errorf("recover interrupted imports: %w", err)
	}
	if err := os.MkdirAll(filepath.Join(devDir, metaDir), 0o700); err != nil {
		return SyncResult{}, fmt.Errorf("create the device folder: %s", diskReason(err))
	}
	versionsRel := path.Join(metaDir, "versions", time.Now().UTC().Format("20060102T150405Z"))
	fillErr := fill(devDir, versionsRel)
	// Record what arrived even when fill failed or stopped: the files are there.
	res, recErr := l.recordFolder(context.WithoutCancel(ctx), userID, device, devDir, versionsRel, report)
	if fillErr != nil {
		return res, fillErr
	}
	return res, recErr
}

func (l *Library) recordFolder(ctx context.Context, userID, device, devDir, versionsRel string, report func(int)) (SyncResult, error) {
	files, err := l.store.AllLibraryFiles(ctx, userID, device)
	if err != nil {
		return SyncResult{}, err
	}
	known := make(map[string]domain.LibraryFile, len(files))
	for _, f := range files {
		known[f.Path] = f
	}
	var res SyncResult
	done := 0
	err = filepath.WalkDir(devDir, func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil // unreadable entry: skipped, the next sync tries again
		}
		rel, _ := filepath.Rel(devDir, name)
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if rel == metaDir {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		if done++; report != nil && done%200 == 0 {
			report(done)
		}
		if err := validateLibraryPath(rel); err != nil {
			res.Exclusions = append(res.Exclusions, domain.Exclusion{Item: "/" + rel, Reason: "the name cannot be stored"})
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		old, inDB := known[rel]
		if inDB && old.Size == info.Size() && old.ModTime.Unix() == info.ModTime().Unix() {
			res.Unchanged++
			return nil
		}
		sum, size, err := hashFile(ctx, name)
		if err != nil {
			res.Exclusions = append(res.Exclusions, domain.Exclusion{Item: "/" + rel, Reason: "the copy cannot be read"})
			return nil
		}
		rec := domain.LibraryFile{UserID: userID, Device: device, Path: rel, Size: size, ModTime: info.ModTime().UTC(), SHA256: sum}
		var ver *domain.LibraryVersion
		switch {
		case !inDB:
			res.New++
			res.Bytes += size
		case old.SHA256 == sum:
			res.Unchanged++ // same content, new time: only the record changes
		default:
			res.Changed++
			res.Bytes += size
			stored := path.Join(versionsRel, rel)
			if _, err := os.Stat(filepath.Join(devDir, filepath.FromSlash(stored))); err == nil {
				ver = &domain.LibraryVersion{UserID: userID, Device: device, Path: rel, StoredPath: stored,
					Size: old.Size, ModTime: old.ModTime, SHA256: old.SHA256}
			}
		}
		return l.store.SaveLibraryFile(ctx, rec, ver)
	})
	if err != nil {
		return res, err
	}
	if res.New > 0 || res.Changed > 0 {
		if err := l.WriteManifest(ctx, userID, device); err != nil {
			return res, fmt.Errorf("write manifest: %w", err)
		}
	}
	return res, nil
}
