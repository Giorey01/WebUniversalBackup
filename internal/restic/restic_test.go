package restic

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// testRepo returns an initialized repository, or skips when restic is not installed.
func testRepo(t *testing.T) Repo {
	t.Helper()
	bin, err := exec.LookPath("restic")
	if err != nil {
		t.Skip("restic not installed; integration test skipped")
	}
	dir := t.TempDir()
	r := Repo{Bin: bin, Path: filepath.Join(dir, "repo"), Password: "test password", CacheDir: filepath.Join(dir, "cache")}
	if r.Initialized() {
		t.Fatal("initialized before Init")
	}
	if err := r.Init(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !r.Initialized() {
		t.Fatal("not initialized after Init")
	}
	return r
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestBackupListDumpForget(t *testing.T) {
	r := testRepo(t)
	ctx := context.Background()
	src := t.TempDir()
	write(t, filepath.Join(src, "DCIM", "a.jpg"), "photo a")
	write(t, filepath.Join(src, "DCIM", "sub", "b.jpg"), "photo b")
	write(t, filepath.Join(src, "secret.txt"), "unreadable")
	if os.Getuid() != 0 { // root reads everything
		os.Chmod(filepath.Join(src, "secret.txt"), 0)
	}

	res, err := r.Backup(ctx, src, BackupOptions{Host: "phone", Tags: []string{"wub:test"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.SnapshotID == "" || res.Summary.TotalFilesProcessed < 2 {
		t.Fatalf("result: %+v", res)
	}
	if os.Getuid() != 0 && (len(res.Skipped) != 1 || res.Skipped[0].Item != "/secret.txt") {
		t.Fatalf("expected the unreadable file to be reported: %+v (uid %d)", res, os.Getuid())
	}

	snaps, err := r.Snapshots(ctx)
	if err != nil || len(snaps) != 1 || snaps[0].Hostname != "phone" || snaps[0].Summary == nil {
		t.Fatalf("snapshots: %+v %v", snaps, err)
	}
	id := snaps[0].ID

	self, kids, err := r.List(ctx, id, "/")
	if err != nil || self.Type != "dir" || len(kids) < 1 {
		t.Fatalf("list root: %+v %+v %v", self, kids, err)
	}
	self, kids, err = r.List(ctx, id, "/DCIM")
	if err != nil || self.Type != "dir" || len(kids) != 2 {
		t.Fatalf("list DCIM: %+v %+v %v", self, kids, err)
	}
	self, _, err = r.List(ctx, id, "/DCIM/a.jpg")
	if err != nil || self.Type != "file" || self.Size != 7 {
		t.Fatalf("list file: %+v %v", self, err)
	}
	if _, _, err := r.List(ctx, id, "/nope"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing path: %v", err)
	}
	if _, _, err := r.List(ctx, "deadbeef", "/"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing snapshot: %v", err)
	}
	if _, _, err := r.List(ctx, "latest", "/"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("non-hex id accepted: %v", err)
	}

	var buf bytes.Buffer
	if err := r.Dump(ctx, id, "/DCIM/a.jpg", false, &buf); err != nil || buf.String() != "photo a" {
		t.Fatalf("dump file: %q %v", buf.String(), err)
	}
	buf.Reset()
	if err := r.Dump(ctx, id, "/DCIM", true, &buf); err != nil {
		t.Fatal(err)
	}
	zr, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, f := range zr.File {
		names[f.Name] = true
	}
	if !names["DCIM/a.jpg"] || !names["DCIM/sub/b.jpg"] {
		t.Fatalf("zip entries: %v", names)
	}

	if err := r.Forget(ctx, id); err != nil {
		t.Fatal(err)
	}
	if err := r.Forget(ctx, id); !errors.Is(err, ErrNotFound) {
		t.Fatalf("forget twice: %v", err)
	}
	if err := r.Prune(ctx); err != nil {
		t.Fatal(err)
	}
	if err := r.Check(ctx, 10); err != nil {
		t.Fatal(err)
	}
}

func TestCancelStopsRestic(t *testing.T) {
	r := testRepo(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := r.Snapshots(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
}

func TestHostStartingWithDash(t *testing.T) {
	r := testRepo(t)
	src := t.TempDir()
	write(t, filepath.Join(src, "a.txt"), "x")
	if _, err := r.Backup(context.Background(), src, BackupOptions{Host: "--dry-run"}, nil); err != nil {
		t.Fatal(err)
	}
	snaps, err := r.Snapshots(context.Background())
	if err != nil || len(snaps) != 1 || snaps[0].Hostname != "--dry-run" {
		t.Fatalf("host taken as a flag: %+v %v", snaps, err)
	}
}

func TestErrorLogHidesOutput(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&buf, nil))
	log.Error("job failed", "err", &Error{Op: "backup", ExitCode: 1, Stderr: "open /secret/diary.txt: denied"})
	if strings.Contains(buf.String(), "diary") || !strings.Contains(buf.String(), `"exit_code":1`) {
		t.Fatalf("log: %s", buf.String())
	}
}
