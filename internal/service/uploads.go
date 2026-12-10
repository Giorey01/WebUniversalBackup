package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/giorey01/webuniversalbackup/internal/domain"
	"github.com/giorey01/webuniversalbackup/internal/jobs"
	"github.com/giorey01/webuniversalbackup/internal/restic"
)

// UploadStore keeps uploads and the files declared in them.
type UploadStore interface {
	CreateUpload(ctx context.Context, userID, deviceName, mode string, expiresAt time.Time) (domain.Upload, error)
	// TouchDevice registers the user's device by name (creating it on first use).
	TouchDevice(ctx context.Context, userID, name string) (domain.Device, error)
	GetUpload(ctx context.Context, userID, id string) (domain.Upload, error)
	ListUploads(ctx context.Context, userID string, limit int) ([]domain.Upload, error)
	SetUploadStatus(ctx context.Context, userID, id, from, to, jobID string) error
	ExpiredUploads(ctx context.Context, now time.Time) ([]domain.Upload, error)
	StalledUploads(ctx context.Context) ([]domain.Upload, error)
	FinishedUploads(ctx context.Context) ([]domain.Upload, error)

	AddUploadFile(ctx context.Context, f domain.UploadFile) (domain.UploadFile, error)
	GetUploadFile(ctx context.Context, uploadID, fileID string) (domain.UploadFile, error)
	ListUploadFiles(ctx context.Context, uploadID string) ([]domain.UploadFile, error)
	SetFileReceived(ctx context.Context, fileID string, received int64, complete bool) error
	PathConflicts(ctx context.Context, uploadID, path string, ancestors []string) (bool, error)
	StagedBytes(ctx context.Context, userID string) (int64, error)
}

// JobStarter starts and reads jobs (jobs.Manager).
type JobStarter interface {
	CreateInternal(ctx context.Context, userID, kind string, params json.RawMessage, idempotencyKey string) (domain.Job, bool, error)
	Get(ctx context.Context, userID, id string) (domain.Job, error)
}

// UploadBackupKind is the job kind that backs up a committed upload.
const UploadBackupKind = "upload_backup"

type UploadsConfig struct {
	StagingDir   string        // one subdirectory per open upload
	MaxFileSize  int64         // 0: no limit
	StagingQuota int64         // bytes per user waiting in uploads; 0: no limit
	MinFreeSpace int64         // kept free on the staging disk
	TTL          time.Duration // how long an upload stays open
}

// Uploads receives files from a browser in resumable chunks, then backs them up as
// one snapshot. Nothing a user declared is silently dropped: files refused or left
// incomplete become exclusions of the backup job.
type Uploads struct {
	store UploadStore
	jobs  JobStarter
	cfg   UploadsConfig
	log   *slog.Logger
	// freeSpace reports available bytes on the staging disk; replaceable in tests.
	freeSpace func(dir string) (int64, error)

	// Lock order: uploadLocks, then declareLocks or fileLocks, then userLocks.
	// uploadLocks is shared by AddFile and WriteChunk and exclusive for state
	// changes (commit, abort, expiry, job start), so a state change waits for
	// chunks in flight and no chunk is written after it.
	uploadLocks  keyedRWMutex
	declareLocks keyedMutex // one AddFile at a time per upload (path checks)
	fileLocks    keyedMutex // one WriteChunk at a time per file
	userLocks    keyedMutex // quota check and reservation, across a user's uploads
}

func NewUploads(store UploadStore, jobStarter JobStarter, cfg UploadsConfig, log *slog.Logger) *Uploads {
	return &Uploads{store: store, jobs: jobStarter, cfg: cfg, log: log, freeSpace: diskFree}
}

func diskFree(dir string) (int64, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		return 0, err
	}
	return int64(st.Bavail) * int64(st.Bsize), nil
}

func (u *Uploads) stagingDir(uploadID string) string {
	return filepath.Join(u.cfg.StagingDir, uploadID)
}

var errNoUpload = domain.NotFound("You have no upload with this id.")

func (u *Uploads) get(ctx context.Context, p domain.Principal, id string) (domain.Upload, error) {
	up, err := u.store.GetUpload(ctx, p.User.ID, id)
	if errors.Is(err, domain.ErrNotFound) {
		return domain.Upload{}, errNoUpload
	}
	return up, err
}

func cleanDeviceName(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "browser", nil
	}
	if utf8.RuneCountInString(s) > 64 || strings.IndexFunc(s, unicode.IsControl) >= 0 {
		return "", domain.Invalid("invalid_device_name", "The device name must be 1 to 64 printable characters.")
	}
	return s, nil
}

// Create opens an upload. deviceName labels the backup, such as "Giulia's iPhone";
// in plain mode it is also the name of the device folder. mode is
// domain.StorageEncrypted (the default) or domain.StoragePlain.
func (u *Uploads) Create(ctx context.Context, p domain.Principal, deviceName, mode string) (domain.Upload, error) {
	name, err := cleanDeviceName(deviceName)
	if err != nil {
		return domain.Upload{}, err
	}
	switch mode {
	case "":
		mode = domain.StorageEncrypted
	case domain.StorageEncrypted:
	case domain.StoragePlain:
		if err := validateDeviceDir(name); err != nil {
			return domain.Upload{}, err
		}
	default:
		return domain.Upload{}, domain.Invalid("invalid_mode", `The mode must be "encrypted" or "plain".`)
	}
	if _, err := u.store.TouchDevice(ctx, p.User.ID, name); err != nil {
		return domain.Upload{}, err
	}
	return u.store.CreateUpload(ctx, p.User.ID, name, mode, time.Now().Add(u.cfg.TTL))
}

func (u *Uploads) List(ctx context.Context, p domain.Principal) ([]domain.Upload, error) {
	return u.store.ListUploads(ctx, p.User.ID, 50)
}

// Get returns an upload with its files, so a client can see what to resume.
func (u *Uploads) Get(ctx context.Context, p domain.Principal, id string) (domain.Upload, []domain.UploadFile, error) {
	up, err := u.get(ctx, p, id)
	if err != nil {
		return domain.Upload{}, nil, err
	}
	files, err := u.store.ListUploadFiles(ctx, id)
	return up, files, err
}

// ValidateUploadPath checks a relative, slash-separated path sent by a client.
// It must already be clean: no leading slash, no "." or ".." parts, no empty parts.
func ValidateUploadPath(p string) error {
	bad := func(why string) error {
		return domain.Invalid("invalid_path", "The path is not valid: "+why+".")
	}
	switch {
	case p == "" || len(p) > 1024:
		return bad("it must be 1 to 1024 bytes long")
	case !utf8.ValidString(p):
		return bad("it must be UTF-8")
	case strings.IndexFunc(p, unicode.IsControl) >= 0:
		return bad("it must not contain control characters")
	case strings.HasPrefix(p, "/") || path.Clean(p) != p || p == "." || p == ".." || strings.HasPrefix(p, "../"):
		return bad(`use a relative path such as "DCIM/Camera/IMG_0001.jpg"`)
	}
	for _, part := range strings.Split(p, "/") {
		if len(part) > 255 {
			return bad("each name must be at most 255 bytes")
		}
	}
	return nil
}

type AddFileInput struct {
	Path       string
	Size       int64
	ModifiedAt *time.Time
}

// AddFile declares a file before its bytes are sent. A file the server will not
// take (too large, over quota) is still recorded, as rejected, so the backup
// reports it as an exclusion.
func (u *Uploads) AddFile(ctx context.Context, p domain.Principal, uploadID string, in AddFileInput) (domain.UploadFile, error) {
	if err := ValidateUploadPath(in.Path); err != nil {
		return domain.UploadFile{}, err
	}
	if in.Size < 0 {
		return domain.UploadFile{}, domain.Invalid("invalid_size", "size must be zero or more bytes.")
	}
	unlockUpload := u.uploadLocks.RLock(uploadID)
	defer unlockUpload()
	unlockDeclare := u.declareLocks.Lock(uploadID)
	defer unlockDeclare()
	up, err := u.get(ctx, p, uploadID)
	if err != nil {
		return domain.UploadFile{}, err
	}
	if up.Status != domain.UploadOpen {
		return domain.UploadFile{}, errClosed(up)
	}
	var ancestors []string
	for d := path.Dir(in.Path); d != "."; d = path.Dir(d) {
		ancestors = append(ancestors, d)
	}
	if clash, err := u.store.PathConflicts(ctx, uploadID, in.Path, ancestors); err != nil {
		return domain.UploadFile{}, err
	} else if clash {
		return domain.UploadFile{}, domain.Conflict("path_conflict",
			"This upload already has a file at this path, or a file where this path needs a folder.")
	}

	f := domain.UploadFile{UploadID: uploadID, Path: in.Path, Size: in.Size, ModifiedAt: in.ModifiedAt, Status: domain.FilePending}
	// The declared size is reserved by the insert below; hold the user's lock from
	// the quota check to the insert, so parallel uploads cannot both take the same space.
	unlockUser := u.userLocks.Lock(p.User.ID)
	defer unlockUser()
	switch staged, err := u.store.StagedBytes(ctx, p.User.ID); {
	case err != nil:
		return domain.UploadFile{}, err
	case u.cfg.MaxFileSize > 0 && in.Size > u.cfg.MaxFileSize:
		f.Status, f.RejectReason = domain.FileRejected, fmt.Sprintf("larger than the server limit of %d bytes", u.cfg.MaxFileSize)
	case u.cfg.StagingQuota > 0 && in.Size > u.cfg.StagingQuota-staged: // no overflow
		f.Status, f.RejectReason = domain.FileRejected,
			"over the space allowed for files waiting to be backed up; back up your other uploads first"
	}
	if f.Status == domain.FilePending {
		free, err := u.freeSpace(u.cfg.StagingDir)
		if err == nil && free-in.Size < u.cfg.MinFreeSpace {
			return domain.UploadFile{}, domain.InsufficientStorage("The server is running out of disk space. Try again later or ask the administrator.")
		}
	}
	created, err := u.store.AddUploadFile(ctx, f)
	if errors.Is(err, domain.ErrConflict) {
		return domain.UploadFile{}, domain.Conflict("path_conflict", "This upload already has a file at this path.")
	}
	if err == nil && created.Status == domain.FilePending && created.Size == 0 {
		// Nothing to send: create the empty file now.
		return u.finishFile(ctx, up, created, 0)
	}
	return created, err
}

func errClosed(up domain.Upload) error {
	return domain.Conflict("upload_closed", fmt.Sprintf("This upload is %s and takes no more files.", up.Status))
}

// WriteChunk appends bytes to a declared file, starting at offset, which must equal
// the bytes already received. After an interruption, read the file's received
// count with Get and continue from there.
func (u *Uploads) WriteChunk(ctx context.Context, p domain.Principal, uploadID, fileID string, offset int64, body io.Reader) (domain.UploadFile, error) {
	unlockUpload := u.uploadLocks.RLock(uploadID)
	defer unlockUpload()
	unlock := u.fileLocks.Lock(fileID)
	defer unlock()
	up, err := u.get(ctx, p, uploadID)
	if err != nil {
		return domain.UploadFile{}, err
	}
	if up.Status != domain.UploadOpen {
		return domain.UploadFile{}, errClosed(up)
	}
	f, err := u.store.GetUploadFile(ctx, uploadID, fileID)
	if errors.Is(err, domain.ErrNotFound) {
		return domain.UploadFile{}, domain.NotFound("This upload has no file with this id.")
	}
	if err != nil {
		return domain.UploadFile{}, err
	}
	switch {
	case f.Status == domain.FileRejected:
		return domain.UploadFile{}, domain.Conflict("file_rejected", "This file was refused: "+f.RejectReason+".")
	case f.Status == domain.FileComplete:
		return domain.UploadFile{}, domain.Conflict("file_complete", "This file is already complete.")
	case offset != f.Received:
		return domain.UploadFile{}, domain.Conflict("offset_mismatch",
			fmt.Sprintf("The server has %d bytes of this file; send the bytes from offset %d.", f.Received, f.Received))
	}

	dst := filepath.Join(u.stagingDir(uploadID), filepath.FromSlash(f.Path))
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return domain.UploadFile{}, err
	}
	file, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE, 0o600)
	if err != nil {
		return domain.UploadFile{}, err
	}
	defer file.Close()
	// Drop bytes past the recorded count: they were written but never acknowledged.
	if err := file.Truncate(offset); err != nil {
		return domain.UploadFile{}, err
	}
	if _, err := file.Seek(offset, io.SeekStart); err != nil {
		return domain.UploadFile{}, err
	}
	remaining := f.Size - offset
	n, copyErr := io.Copy(file, io.LimitReader(body, remaining+1))
	if n > remaining {
		_ = file.Truncate(offset)
		return domain.UploadFile{}, domain.TooLarge("too_many_bytes",
			fmt.Sprintf("The file was declared as %d bytes; this chunk goes past the end.", f.Size))
	}
	// Keep what arrived even if the connection broke, so the client resumes from there.
	if err := file.Sync(); err != nil {
		return domain.UploadFile{}, err
	}
	received := offset + n
	if received == f.Size {
		if err := file.Close(); err != nil {
			return domain.UploadFile{}, err
		}
		return u.finishFile(ctx, up, f, received)
	}
	if err := u.store.SetFileReceived(context.WithoutCancel(ctx), f.ID, received, false); err != nil {
		return domain.UploadFile{}, err
	}
	f.Received = received
	if copyErr != nil {
		return f, copyErr
	}
	return f, nil
}

// finishFile marks a file complete and applies its modification time.
func (u *Uploads) finishFile(ctx context.Context, up domain.Upload, f domain.UploadFile, received int64) (domain.UploadFile, error) {
	dst := filepath.Join(u.stagingDir(up.ID), filepath.FromSlash(f.Path))
	if received == 0 {
		if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
			return domain.UploadFile{}, err
		}
		if err := os.WriteFile(dst, nil, 0o600); err != nil {
			return domain.UploadFile{}, err
		}
	}
	if f.ModifiedAt != nil {
		_ = os.Chtimes(dst, *f.ModifiedAt, *f.ModifiedAt)
	}
	if err := u.store.SetFileReceived(context.WithoutCancel(ctx), f.ID, received, true); err != nil {
		return domain.UploadFile{}, err
	}
	f.Received, f.Status = received, domain.FileComplete
	return f, nil
}

// Commit starts the backup of an upload and closes it to new files. Committing
// again returns the same job. With dryRun the job only reports what the backup
// would do: the upload stays open and nothing is stored.
func (u *Uploads) Commit(ctx context.Context, p domain.Principal, uploadID string, dryRun bool) (domain.Job, error) {
	unlock := u.uploadLocks.Lock(uploadID)
	defer unlock()
	up, err := u.get(ctx, p, uploadID)
	if err != nil {
		return domain.Job{}, err
	}
	switch up.Status {
	case domain.UploadCommitted, domain.UploadDone:
		if dryRun {
			return domain.Job{}, errClosed(up)
		}
		return u.jobs.Get(ctx, p.User.ID, up.JobID)
	case domain.UploadOpen:
	default:
		return domain.Job{}, errClosed(up)
	}
	files, err := u.store.ListUploadFiles(ctx, uploadID)
	if err != nil {
		return domain.Job{}, err
	}
	if len(files) == 0 {
		return domain.Job{}, domain.Invalid("empty_upload", "Add at least one file before starting the backup.")
	}
	params, _ := json.Marshal(uploadBackupParams{UploadID: uploadID, DryRun: dryRun, Device: up.DeviceName})
	job, _, err := u.jobs.CreateInternal(ctx, p.User.ID, UploadBackupKind, params, "")
	if err != nil {
		return domain.Job{}, err
	}
	if dryRun {
		return job, nil
	}
	if err := u.store.SetUploadStatus(ctx, p.User.ID, uploadID, domain.UploadOpen, domain.UploadCommitted, job.ID); err != nil {
		return domain.Job{}, err
	}
	return job, nil
}

// Abort discards an open upload and its files.
func (u *Uploads) Abort(ctx context.Context, p domain.Principal, uploadID string) error {
	unlock := u.uploadLocks.Lock(uploadID)
	defer unlock()
	up, err := u.get(ctx, p, uploadID)
	if err != nil {
		return err
	}
	if up.Status != domain.UploadOpen {
		return errClosed(up)
	}
	if err := u.store.SetUploadStatus(ctx, p.User.ID, uploadID, domain.UploadOpen, domain.UploadAborted, ""); err != nil {
		return err
	}
	return os.RemoveAll(u.stagingDir(uploadID))
}

// Sweep expires abandoned uploads and reopens those whose backup did not succeed,
// so the user can try again. Call it periodically.
func (u *Uploads) Sweep(ctx context.Context) error {
	expired, err := u.store.ExpiredUploads(ctx, time.Now())
	if err != nil {
		return err
	}
	for _, up := range expired {
		unlock := u.uploadLocks.Lock(up.ID)
		err := u.store.SetUploadStatus(ctx, up.UserID, up.ID, domain.UploadOpen, domain.UploadExpired, "")
		if err == nil {
			err = os.RemoveAll(u.stagingDir(up.ID))
		}
		unlock()
		if err != nil && !errors.Is(err, domain.ErrNotFound) {
			u.log.Error("expire upload", "upload_id", up.ID, "err", err)
		}
	}
	finished, err := u.store.FinishedUploads(ctx)
	if err != nil {
		return err
	}
	for _, up := range finished {
		unlock := u.uploadLocks.Lock(up.ID)
		u.finish(ctx, up.UserID, up.ID, u.stagingDir(up.ID))
		unlock()
	}
	stalled, err := u.store.StalledUploads(ctx)
	if err != nil {
		return err
	}
	for _, up := range stalled {
		if err := u.store.SetUploadStatus(ctx, up.UserID, up.ID, domain.UploadCommitted, domain.UploadOpen, ""); err != nil &&
			!errors.Is(err, domain.ErrNotFound) {
			u.log.Error("reopen upload", "upload_id", up.ID, "err", err)
		}
	}
	return nil
}

// claim makes sure the upload is committed to this job before the job touches it.
// Commit creates the job before it marks the upload, so the job may start first:
// the exclusive lock waits for Commit to finish. If the server stopped between
// the two steps, the upload is still open with no job: the job adopts it.
func (u *Uploads) claim(ctx context.Context, userID, uploadID, jobID string) (domain.Upload, error) {
	unlock := u.uploadLocks.Lock(uploadID)
	defer unlock()
	up, err := u.store.GetUpload(ctx, userID, uploadID)
	if err != nil {
		return domain.Upload{}, fmt.Errorf("load upload: %w", err)
	}
	switch {
	case up.Status == domain.UploadCommitted && up.JobID == jobID:
		return up, nil
	case up.Status == domain.UploadOpen && up.JobID == "":
		if err := u.store.SetUploadStatus(ctx, userID, uploadID, domain.UploadOpen, domain.UploadCommitted, jobID); err != nil {
			return domain.Upload{}, err
		}
		up.Status, up.JobID = domain.UploadCommitted, jobID
		return up, nil
	}
	return domain.Upload{}, errors.New("this upload is not waiting for this job")
}

// UploadBackupJob backs up a committed upload into the user's repository.
type UploadBackupJob struct {
	Uploads *Uploads
	Repos   *Repositories
	Library *Library
}

type uploadBackupParams struct {
	UploadID string `json:"upload_id"`
	DryRun   bool   `json:"dry_run,omitempty"`
	Device   string `json:"device,omitempty"` // shown in the activity log while the job runs
}

func (j UploadBackupJob) ValidateParams(raw json.RawMessage) error {
	var p uploadBackupParams
	if err := json.Unmarshal(raw, &p); err != nil || p.UploadID == "" {
		return errors.New("upload_id is required; start this job with POST /v1/uploads/{id}/commit")
	}
	return nil
}

func (j UploadBackupJob) Run(ctx context.Context, run jobs.Run) (out jobs.Outcome, err error) {
	var params uploadBackupParams
	_ = json.Unmarshal(run.Job.Params, &params)
	u := j.Uploads
	userID := run.Job.UserID
	up, err := u.store.GetUpload(ctx, userID, params.UploadID)
	if err != nil {
		return jobs.Outcome{}, fmt.Errorf("load upload: %w", err)
	}
	if params.DryRun {
		// A dry run reads only complete files, which never change again, and
		// moves or deletes nothing. It holds no lock while it runs, so a commit is
		// not delayed by it; if the real backup finishes first and removes the
		// staged files, the dry run reports them as unreadable.
		if up.Status != domain.UploadOpen {
			return jobs.Outcome{}, errors.New("this upload is no longer open")
		}
	} else if up, err = u.claim(ctx, userID, up.ID, run.Job.ID); err != nil {
		return jobs.Outcome{}, err
	}
	defer func() {
		if params.DryRun {
			return
		}
		if err != nil { // let the user commit again; staged files are kept
			_ = u.store.SetUploadStatus(context.WithoutCancel(ctx), userID, up.ID, domain.UploadCommitted, domain.UploadOpen, "")
		}
	}()

	files, err := u.store.ListUploadFiles(ctx, up.ID)
	if err != nil {
		return jobs.Outcome{}, err
	}
	dir := u.stagingDir(up.ID)
	var exclusions []domain.Exclusion
	var ready []domain.UploadFile
	var complete, totalBytes int64
	for _, f := range files {
		local := filepath.Join(dir, filepath.FromSlash(f.Path))
		switch f.Status {
		case domain.FileRejected:
			exclusions = append(exclusions, domain.Exclusion{Item: "/" + f.Path, Reason: "refused: " + f.RejectReason})
		case domain.FilePending:
			exclusions = append(exclusions, domain.Exclusion{Item: "/" + f.Path,
				Reason: fmt.Sprintf("upload incomplete: %d of %d bytes received", f.Received, f.Size)})
			if !params.DryRun {
				_ = os.Remove(local) // a partial file must not end up in the backup
			}
		case domain.FileComplete:
			if st, err := os.Stat(local); err != nil || st.Size() != f.Size {
				exclusions = append(exclusions, domain.Exclusion{Item: "/" + f.Path, Reason: "the stored copy is missing or damaged"})
				if !params.DryRun {
					_ = os.Remove(local)
				}
				continue
			}
			complete++
			totalBytes += f.Size
			ready = append(ready, f)
		}
	}
	if complete == 0 {
		return jobs.Outcome{}, fmt.Errorf("no file was uploaded completely, so nothing was backed up (%d files not included)", len(exclusions))
	}
	if up.Mode == domain.StoragePlain {
		return j.runPlain(ctx, run, up, dir, ready, exclusions, params.DryRun)
	}

	run.Report(jobs.Progress{Phase: "opening repository"})
	// A dry run must not create the repository: without one, everything is new.
	archive, err := j.Repos.Open(ctx, userID, !params.DryRun)
	if params.DryRun && errors.Is(err, errNoRepository) {
		return jobs.Outcome{
			Result: map[string]any{
				"dry_run": true, "mode": up.Mode, "device": up.DeviceName, "upload_id": up.ID,
				"files": complete, "bytes": totalBytes, "files_new": complete, "files_changed": 0,
				"files_unmodified": 0, "data_added": totalBytes,
			},
			Exclusions: exclusions,
		}, nil
	}
	if err != nil {
		return jobs.Outcome{}, err
	}
	// After a crash between the snapshot and the job's result, the upload is
	// committed again: reuse the snapshot its tag points to instead of a second one.
	tag := "wub:upload=" + up.ID
	if !params.DryRun {
		if snaps, err := archive.Snapshots(ctx); err == nil {
			for _, s := range snaps {
				if slices.Contains(s.Tags, tag) {
					u.finish(context.WithoutCancel(ctx), userID, up.ID, dir)
					return jobs.Outcome{
						Result: map[string]any{"mode": up.Mode, "snapshot_id": s.ID, "device": up.DeviceName,
							"upload_id": up.ID, "recovered": true},
						Exclusions: exclusions,
					}, nil
				}
			}
		}
	}
	res, err := archive.Backup(ctx, dir, restic.BackupOptions{
		Host:   up.DeviceName,
		Tags:   []string{"wub:source=browser", tag},
		DryRun: params.DryRun,
	}, func(s restic.Status) {
		run.Report(jobs.Progress{Phase: "backing up", Done: s.FilesDone, Total: s.TotalFiles, Unit: "files",
			BytesDone: s.BytesDone, BytesTotal: s.TotalBytes, Current: currentFiles(dir, s.CurrentFiles)})
	})
	if err != nil {
		return jobs.Outcome{}, err
	}
	for _, s := range res.Skipped {
		exclusions = append(exclusions, domain.Exclusion{Item: s.Item, Reason: "could not be read: " + s.Message})
	}

	if params.DryRun {
		run.Report(jobs.Progress{Phase: "done", Done: complete, Total: complete, Unit: "files", BytesDone: totalBytes, BytesTotal: totalBytes})
		return jobs.Outcome{
			Result: map[string]any{
				"dry_run": true, "mode": up.Mode, "device": up.DeviceName, "upload_id": up.ID,
				"files": res.Summary.TotalFilesProcessed, "bytes": res.Summary.TotalBytesProcessed,
				"files_new": res.Summary.FilesNew, "files_changed": res.Summary.FilesChanged,
				"files_unmodified": res.Summary.FilesUnmodified, "data_added": res.Summary.DataAdded,
			},
			Exclusions: exclusions,
		}, nil
	}

	// The snapshot exists: from here on, failures are logged, not returned.
	bg := context.WithoutCancel(ctx)
	u.finish(bg, userID, up.ID, dir)
	if err := j.Repos.UpdateSize(bg, userID); err != nil {
		u.log.Error("update repository size", "user_id", userID, "err", err)
	}
	run.Report(jobs.Progress{Phase: "done", Done: complete, Total: complete, Unit: "files", BytesDone: totalBytes, BytesTotal: totalBytes})
	return jobs.Outcome{
		Result: map[string]any{
			"mode": up.Mode, "snapshot_id": res.SnapshotID, "device": up.DeviceName, "upload_id": up.ID,
			"files": res.Summary.TotalFilesProcessed, "bytes": res.Summary.TotalBytesProcessed,
			"data_added": res.Summary.DataAdded,
		},
		Exclusions: exclusions,
	}, nil
}

// runPlain stores the upload's complete files in the device folder of plain storage.
func (j UploadBackupJob) runPlain(ctx context.Context, run jobs.Run, up domain.Upload, dir string,
	files []domain.UploadFile, exclusions []domain.Exclusion, dryRun bool) (jobs.Outcome, error) {
	if j.Library == nil {
		return jobs.Outcome{}, errors.New("plain storage is not configured on this server")
	}
	phase := "storing"
	if dryRun {
		phase = "comparing"
	}
	res, err := j.Library.Import(ctx, up.UserID, up.DeviceName, dir, files, dryRun,
		func(done, total int, bytesDone, bytesTotal int64, current string) {
			p := jobs.Progress{Phase: phase, Done: int64(done), Total: int64(total), Unit: "files",
				BytesDone: bytesDone, BytesTotal: bytesTotal}
			if current != "" {
				p.Current = []string{current}
			}
			run.Report(p)
		})
	if err != nil {
		return jobs.Outcome{}, err
	}
	exclusions = append(exclusions, res.Exclusions...)
	result := map[string]any{
		"mode": up.Mode, "device": up.DeviceName, "upload_id": up.ID,
		"files_new": res.Summary.New, "files_changed": res.Summary.Changed,
		"files_unmodified": res.Summary.Unchanged, "bytes_stored": res.Summary.BytesToSend,
		"items": res.Items,
	}
	if dryRun {
		result["dry_run"] = true
		return jobs.Outcome{Result: result, Exclusions: exclusions}, nil
	}
	if len(res.Items) == 0 {
		return jobs.Outcome{}, fmt.Errorf("no file could be stored (%d files not included)", len(exclusions))
	}
	u := j.Uploads
	bg := context.WithoutCancel(ctx)
	u.finish(bg, up.UserID, up.ID, dir)
	return jobs.Outcome{Result: result, Exclusions: exclusions}, nil
}

// finish marks a stored upload done, then deletes its staged files. If the mark
// fails, the files are kept: Sweep finishes the job later (see doneUploads).
func (u *Uploads) finish(ctx context.Context, userID, uploadID, dir string) {
	if err := u.store.SetUploadStatus(ctx, userID, uploadID, domain.UploadCommitted, domain.UploadDone, ""); err != nil {
		u.log.Error("mark upload done; staged files kept", "upload_id", uploadID, "err", err)
		return
	}
	if err := os.RemoveAll(dir); err != nil {
		u.log.Error("remove staged files", "upload_id", uploadID, "err", err)
	}
}

// currentFiles turns the paths restic reports (absolute, under dir) into the
// paths of the device, at most three.
func currentFiles(dir string, paths []string) []string {
	var out []string
	for _, p := range paths {
		if len(out) == 3 {
			break
		}
		if filepath.IsAbs(p) {
			if rel, err := filepath.Rel(dir, p); err == nil && !strings.HasPrefix(rel, "..") {
				p = rel
			} else {
				continue
			}
		}
		p = strings.TrimPrefix(filepath.ToSlash(p), "./")
		if p != "" && p != "." {
			out = append(out, p)
		}
	}
	return out
}
