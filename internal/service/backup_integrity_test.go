package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/giorey01/webuniversalbackup/internal/auth"
	"github.com/giorey01/webuniversalbackup/internal/domain"
	"github.com/giorey01/webuniversalbackup/internal/jobs"
	"github.com/giorey01/webuniversalbackup/internal/store"
)

type rig struct {
	t       *testing.T
	st      *store.Store
	jm      *jobs.Manager
	uploads *Uploads
	lib     *Library
	user    domain.Principal
	staging string
	libDir  string
}

// newRig wires uploads and plain storage over SQLite, with libDir as the library.
func newRig(t *testing.T, libDir string, quota int64) *rig {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	st, err := store.OpenMemory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	jm := jobs.NewManager(st, log, 4)
	staging := t.TempDir()
	up := NewUploads(st, jm, UploadsConfig{StagingDir: staging, MaxFileSize: 1 << 30, StagingQuota: quota, TTL: time.Hour}, log)
	up.freeSpace = func(string) (int64, error) { return 1 << 50, nil }
	lib := NewLibrary(st, libDir, log)
	jm.RegisterInternal(UploadBackupKind, UploadBackupJob{Uploads: up, Library: lib})
	wait, err := jm.Start(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cancel(); wait(); st.Close() })
	hash, _ := auth.HashPassword("a long password 1")
	u, err := st.CreateUser(ctx, "g@example.com", hash, false)
	if err != nil {
		t.Fatal(err)
	}
	return &rig{t: t, st: st, jm: jm, uploads: up, lib: lib, user: domain.Principal{User: u}, staging: staging, libDir: libDir}
}

func (r *rig) waitJob(id string) domain.Job {
	r.t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		j, err := r.jm.Get(context.Background(), r.user.User.ID, id)
		if err == nil && domain.IsTerminal(j.Status) {
			return j
		}
		time.Sleep(5 * time.Millisecond)
	}
	r.t.Fatalf("job %s did not finish", id)
	return domain.Job{}
}

// store sends files to plain storage under device and returns the finished job.
func (r *rig) store(device string, files map[string]string) domain.Job {
	r.t.Helper()
	ctx := context.Background()
	up, err := r.uploads.Create(ctx, r.user, device, domain.StoragePlain)
	if err != nil {
		r.t.Fatal(err)
	}
	for p, c := range files {
		f, err := r.uploads.AddFile(ctx, r.user, up.ID, AddFileInput{Path: p, Size: int64(len(c))})
		if err != nil {
			r.t.Fatal(err)
		}
		if len(c) > 0 {
			if _, err := r.uploads.WriteChunk(ctx, r.user, up.ID, f.ID, 0, strings.NewReader(c)); err != nil {
				r.t.Fatal(err)
			}
		}
	}
	job, err := r.uploads.Commit(ctx, r.user, up.ID, false)
	if err != nil {
		r.t.Fatal(err)
	}
	return r.waitJob(job.ID)
}

func (r *rig) devDir(device string) string {
	return filepath.Join(r.libDir, r.user.User.ID, device)
}

func sum(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

// The library may be on another disk than the staging area: storing must copy,
// not rename across filesystems (EXDEV).
func TestPlainImportAcrossFilesystems(t *testing.T) {
	other := "/dev/shm"
	var a, b syscall.Stat_t
	if syscall.Stat(other, &a) != nil || syscall.Stat(os.TempDir(), &b) != nil || a.Dev == b.Dev {
		t.Skip("no second filesystem available (needs /dev/shm on another device than TMPDIR)")
	}
	libDir, err := os.MkdirTemp(other, "wub-lib-")
	if err != nil {
		t.Skip(err)
	}
	t.Cleanup(func() { os.RemoveAll(libDir) })
	r := newRig(t, libDir, 0)
	if j := r.store("Pixel", map[string]string{"a.txt": "one"}); j.Status != domain.JobSucceeded {
		t.Fatalf("first: %s %s", j.Status, j.Error)
	}
	if j := r.store("Pixel", map[string]string{"a.txt": "two"}); j.Status != domain.JobSucceeded {
		t.Fatalf("change: %s %s", j.Status, j.Error)
	}
	if b, _ := os.ReadFile(filepath.Join(r.devDir("Pixel"), "a.txt")); string(b) != "two" {
		t.Fatalf("content: %q", b)
	}
}

// Staged files survive the import until the upload is recorded as done; a
// failed import keeps them for another try.
func TestPlainImportKeepsOnlyCopyOnFailure(t *testing.T) {
	r := newRig(t, t.TempDir(), 0)
	// A file where the device folder needs a directory: the import cannot place it.
	if err := os.MkdirAll(filepath.Join(r.libDir, r.user.User.ID), 0o700); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(r.libDir, r.user.User.ID, "Pixel"), []byte("in the way"), 0o600)
	j := r.store("Pixel", map[string]string{"a.txt": "data"})
	if j.Status != domain.JobFailed {
		t.Fatalf("status %s", j.Status)
	}
	matches, _ := filepath.Glob(filepath.Join(r.staging, "*", "a.txt"))
	if len(matches) != 1 {
		t.Fatalf("staged copy gone after a failed import: %v", matches)
	}
}

// A crash before the rename: the old file is untouched, the new copy and the
// version link are dropped, and the import is forgotten.
func TestRecoverBeforeRename(t *testing.T) {
	r := newRig(t, t.TempDir(), 0)
	r.store("Pixel", map[string]string{"a.txt": "old"})
	dev := r.devDir("Pixel")
	ctx := context.Background()
	os.MkdirAll(filepath.Join(dev, ".wub", "tmp"), 0o700)
	os.WriteFile(filepath.Join(dev, ".wub", "tmp", "import-1"), []byte("new"), 0o600)
	os.MkdirAll(filepath.Join(dev, ".wub", "versions"), 0o700)
	os.Link(filepath.Join(dev, "a.txt"), filepath.Join(dev, ".wub", "versions", "a.v.txt"))
	if err := r.st.BeginLibraryImport(ctx, domain.LibraryPending{UserID: r.user.User.ID, Device: "Pixel", Path: "a.txt",
		Size: 3, ModTime: time.Now(), SHA256: sum("new"), TempPath: ".wub/tmp/import-1",
		VersionPath: ".wub/versions/a.v.txt", OldSize: 3, OldModTime: time.Now(), OldSHA256: sum("old")}); err != nil {
		t.Fatal(err)
	}
	if err := r.lib.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dev, "a.txt")); string(b) != "old" {
		t.Fatalf("file: %q", b)
	}
	for _, p := range []string{".wub/tmp/import-1", ".wub/versions/a.v.txt"} {
		if _, err := os.Stat(filepath.Join(dev, p)); err == nil {
			t.Fatalf("%s left behind", p)
		}
	}
	if ops, _ := r.st.PendingLibraryImports(ctx, "", ""); len(ops) != 0 {
		t.Fatalf("pending: %v", ops)
	}
	files, _ := r.st.AllLibraryFiles(ctx, r.user.User.ID, "Pixel")
	if len(files) != 1 || files[0].SHA256 != sum("old") || files[0].Versions != 0 {
		t.Fatalf("record: %+v", files)
	}
}

// A crash after the rename, before the database: the new content is recorded
// and the previous copy is registered as a version.
func TestRecoverAfterRename(t *testing.T) {
	r := newRig(t, t.TempDir(), 0)
	r.store("Pixel", map[string]string{"a.txt": "old"})
	dev := r.devDir("Pixel")
	ctx := context.Background()
	os.MkdirAll(filepath.Join(dev, ".wub", "versions"), 0o700)
	os.Link(filepath.Join(dev, "a.txt"), filepath.Join(dev, ".wub", "versions", "a.v.txt"))
	os.Remove(filepath.Join(dev, "a.txt"))
	os.WriteFile(filepath.Join(dev, "a.txt"), []byte("new!"), 0o600)
	r.st.BeginLibraryImport(ctx, domain.LibraryPending{UserID: r.user.User.ID, Device: "Pixel", Path: "a.txt",
		Size: 4, ModTime: time.Now(), SHA256: sum("new!"), TempPath: ".wub/tmp/import-1",
		VersionPath: ".wub/versions/a.v.txt", OldSize: 3, OldModTime: time.Now(), OldSHA256: sum("old")})
	if err := r.lib.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	files, _ := r.st.AllLibraryFiles(ctx, r.user.User.ID, "Pixel")
	if len(files) != 1 || files[0].SHA256 != sum("new!") || files[0].Versions != 1 {
		t.Fatalf("record: %+v", files)
	}
	vers, _ := r.st.LibraryVersions(ctx, r.user.User.ID, "Pixel", "a.txt")
	if len(vers) != 1 || vers[0].SHA256 != sum("old") {
		t.Fatalf("versions: %+v", vers)
	}
	manifest, _ := os.ReadFile(filepath.Join(dev, ".wub", "MANIFEST.sha256"))
	if !strings.Contains(string(manifest), sum("new!")) {
		t.Fatalf("manifest not rewritten: %s", manifest)
	}
}

// Commit creates the job before marking the upload; the job must never start
// on a still-open upload and fail.
func TestCommitNeverRacesItsJob(t *testing.T) {
	r := newRig(t, t.TempDir(), 0)
	for i := 0; i < 30; i++ {
		if j := r.store("Pixel", map[string]string{"f.txt": strings.Repeat("x", i+1)}); j.Status != domain.JobSucceeded {
			t.Fatalf("round %d: %s %s", i, j.Status, j.Error)
		}
	}
}

// A job created by a commit that crashed before marking the upload adopts it.
func TestJobAdoptsUploadAfterCrashedCommit(t *testing.T) {
	r := newRig(t, t.TempDir(), 0)
	ctx := context.Background()
	up, _ := r.uploads.Create(ctx, r.user, "Pixel", domain.StoragePlain)
	f, _ := r.uploads.AddFile(ctx, r.user, up.ID, AddFileInput{Path: "a.txt", Size: 1})
	r.uploads.WriteChunk(ctx, r.user, up.ID, f.ID, 0, strings.NewReader("x"))
	// The job exists, the upload was never marked committed.
	job, _, err := r.jm.CreateInternal(ctx, r.user.User.ID, UploadBackupKind, []byte(`{"upload_id":"`+up.ID+`"}`), "")
	if err != nil {
		t.Fatal(err)
	}
	if j := r.waitJob(job.ID); j.Status != domain.JobSucceeded {
		t.Fatalf("%s %s", j.Status, j.Error)
	}
	if got, _ := r.st.GetUpload(ctx, r.user.User.ID, up.ID); got.Status != domain.UploadDone {
		t.Fatalf("upload %s", got.Status)
	}
}

// Parallel uploads of one user cannot both take the same quota.
func TestQuotaHoldsUnderConcurrency(t *testing.T) {
	r := newRig(t, t.TempDir(), 10)
	ctx := context.Background()
	var wg sync.WaitGroup
	results := make([]domain.UploadFile, 8)
	for i := range results {
		up, _ := r.uploads.Create(ctx, r.user, "Pixel", domain.StoragePlain)
		wg.Add(1)
		go func() {
			defer wg.Done()
			f, err := r.uploads.AddFile(ctx, r.user, up.ID, AddFileInput{Path: "a.bin", Size: 6})
			if err != nil {
				t.Error(err)
			}
			results[i] = f
		}()
	}
	wg.Wait()
	accepted := 0
	for _, f := range results {
		if f.Status == domain.FilePending {
			accepted++
		}
	}
	if accepted != 1 {
		t.Fatalf("%d files of 6 bytes accepted under a 10-byte quota", accepted)
	}
}

// A commit waits for chunks in flight, and no chunk is written after it.
func TestCommitWaitsForChunkInFlight(t *testing.T) {
	r := newRig(t, t.TempDir(), 0)
	ctx := context.Background()
	up, _ := r.uploads.Create(ctx, r.user, "Pixel", domain.StoragePlain)
	f, _ := r.uploads.AddFile(ctx, r.user, up.ID, AddFileInput{Path: "a.txt", Size: 6})
	pr, pw := io.Pipe()
	chunkDone := make(chan error, 1)
	go func() {
		_, err := r.uploads.WriteChunk(ctx, r.user, up.ID, f.ID, 0, pr)
		chunkDone <- err
	}()
	pw.Write([]byte("abc")) // the chunk is now being written
	committed := make(chan domain.Job, 1)
	go func() {
		j, err := r.uploads.Commit(ctx, r.user, up.ID, false)
		if err != nil {
			t.Error(err)
		}
		committed <- j
	}()
	select {
	case <-committed:
		t.Fatal("commit did not wait for the chunk in flight")
	case <-time.After(100 * time.Millisecond):
	}
	pw.Write([]byte("def"))
	pw.Close()
	if err := <-chunkDone; err != nil {
		t.Fatal(err)
	}
	j := r.waitJob((<-committed).ID)
	if j.Status != domain.JobSucceeded {
		t.Fatalf("%s %s %s", j.Status, j.Error, j.Result)
	}
	if _, err := r.uploads.WriteChunk(ctx, r.user, up.ID, f.ID, 6, strings.NewReader("")); err == nil {
		t.Fatal("chunk accepted after commit")
	}
}
