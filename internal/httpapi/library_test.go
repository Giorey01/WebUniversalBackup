package httpapi

import (
	"archive/zip"
	"bytes"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/giorey01/webuniversalbackup/internal/jobs"
	"github.com/giorey01/webuniversalbackup/internal/service"
	"github.com/giorey01/webuniversalbackup/internal/store"
)

// newPlainEnv wires uploads with plain storage only: no restic needed.
func newPlainEnv(t *testing.T) (*env, string) {
	t.Helper()
	data := t.TempDir()
	libDir := filepath.Join(data, "library")
	e := newEnvWith(t, envOptions{extra: func(st *store.Store, jm *jobs.Manager, svc *Services, log *slog.Logger) {
		uploads := service.NewUploads(st, jm, service.UploadsConfig{
			StagingDir: filepath.Join(data, "staging"), MaxFileSize: 1 << 20, TTL: 1 << 40,
		}, log)
		lib := service.NewLibrary(st, libDir, log)
		svc.Uploads, svc.Library = uploads, lib
		svc.Devices = service.NewDevices(st, st, nil, nil, libDir, log, nil)
		jm.Register("library_verify", service.LibraryVerifyJob{Library: lib})
		jm.RegisterInternal(service.UploadBackupKind, service.UploadBackupJob{Uploads: uploads, Library: lib})
	}})
	return e, libDir
}

// sendPlain uploads files in plain mode and commits them; it returns the finished job.
func (e *env) sendPlain(tok, device string, files map[string]string, dryRun bool) map[string]any {
	e.t.Helper()
	r := e.do("POST", "/v1/uploads", tok, map[string]any{"device_name": device, "mode": "plain"})
	if r.status != 201 || r.body["mode"] != "plain" {
		e.t.Fatalf("create: %d %v", r.status, r.body)
	}
	up := r.body["id"].(string)
	for p, content := range files {
		f := e.do("POST", "/v1/uploads/"+up+"/files", tok, map[string]any{"path": p, "size": len(content),
			"modified_at": "2026-01-02T03:04:05Z"})
		if f.status != 201 && f.status != 200 {
			e.t.Fatalf("add %s: %d %v", p, f.status, f.body)
		}
		if len(content) > 0 {
			if st, _, b := e.raw("PUT", "/v1/uploads/"+up+"/files/"+f.body["id"].(string)+"?offset=0", tok, []byte(content)); st != 200 {
				e.t.Fatalf("chunk %s: %d %s", p, st, b)
			}
		}
	}
	c := e.do("POST", "/v1/uploads/"+up+"/commit", tok, map[string]any{"dry_run": dryRun})
	if c.status != 202 {
		e.t.Fatalf("commit: %d %v", c.status, c.body)
	}
	job := e.waitStatus(tok, c.body["id"].(string), "succeeded")
	if dryRun {
		if u := e.do("GET", "/v1/uploads/"+up, tok, nil); u.body["status"] != "open" {
			e.t.Fatalf("dry run closed the upload: %v", u.body)
		}
		e.do("DELETE", "/v1/uploads/"+up, tok, nil)
	}
	return job["result"].(map[string]any)
}

func TestPlainStorage(t *testing.T) {
	e, libDir := newPlainEnv(t)
	e.addUser("g@example.com", "giulia password 1", false)
	e.addUser("x@example.com", "other password 1", false)
	g := e.login("g@example.com", "giulia password 1")
	x := e.login("x@example.com", "other password 1")

	files := map[string]string{"DCIM/a.jpg": "photo-a", "DCIM/b.jpg": "photo-b", "notes.txt": "hello"}

	// Dry run: reports, stores nothing.
	res := e.sendPlain(g, "Pixel", files, true)
	if res["dry_run"] != true || res["files_new"].(float64) != 3 {
		t.Fatalf("dry run: %v", res)
	}
	if _, err := os.Stat(filepath.Join(libDir)); err == nil {
		if entries, _ := os.ReadDir(libDir); len(entries) != 0 {
			t.Fatalf("dry run wrote files: %v", entries)
		}
	}

	res = e.sendPlain(g, "Pixel", files, false)
	if res["files_new"].(float64) != 3 {
		t.Fatalf("first backup: %v", res)
	}

	// Plan from metadata: the same size and time are unchanged.
	plan := e.do("POST", "/v1/library/Pixel/plan", g, map[string]any{"files": []map[string]any{
		{"path": "DCIM/a.jpg", "size": 7, "modified_at": "2026-01-02T03:04:05Z"},
		{"path": "DCIM/b.jpg", "size": 99, "modified_at": "2026-01-02T03:04:05Z"},
		{"path": "DCIM/c.jpg", "size": 3},
	}})
	sum := plan.body["summary"].(map[string]any)
	if plan.status != 200 || sum["unchanged"].(float64) != 1 || sum["changed"].(float64) != 1 || sum["new"].(float64) != 1 {
		t.Fatalf("plan: %d %v", plan.status, plan.body)
	}

	// Change a file: the old copy is kept as a version, never lost.
	res = e.sendPlain(g, "Pixel", map[string]string{"notes.txt": "hello v2", "DCIM/a.jpg": "photo-a"}, false)
	if res["files_changed"].(float64) != 1 || res["files_unmodified"].(float64) != 1 {
		t.Fatalf("second backup: %v", res)
	}
	var userDir string
	entries, _ := os.ReadDir(libDir)
	userDir = filepath.Join(libDir, entries[0].Name())
	dev := filepath.Join(userDir, "Pixel")
	if b, _ := os.ReadFile(filepath.Join(dev, "notes.txt")); string(b) != "hello v2" {
		t.Fatalf("current copy: %q", b)
	}
	versions, _ := filepath.Glob(filepath.Join(dev, ".wub", "versions", "notes.*.txt"))
	if len(versions) != 1 {
		t.Fatalf("versions: %v", versions)
	}
	if b, _ := os.ReadFile(versions[0]); string(b) != "hello" {
		t.Fatalf("old copy: %q", b)
	}

	// The manifest checks with sha256sum.
	manifest, _ := os.ReadFile(filepath.Join(dev, ".wub", "MANIFEST.sha256"))
	if strings.Count(string(manifest), "\n") != 3 {
		t.Fatalf("manifest: %s", manifest)
	}
	if _, err := exec.LookPath("sha256sum"); err == nil {
		cmd := exec.Command("sha256sum", "--quiet", "-c", ".wub/MANIFEST.sha256")
		cmd.Dir = dev
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("sha256sum -c: %v %s", err, out)
		}
	}

	// Browse hides .wub; others see nothing.
	if r := e.do("GET", "/v1/library", g, nil); len(r.body["devices"].([]any)) != 1 {
		t.Fatalf("devices: %v", r.body)
	}
	if r := e.do("GET", "/v1/library", x, nil); len(r.body["devices"].([]any)) != 0 {
		t.Fatalf("other user sees devices: %v", r.body)
	}
	tree := e.do("GET", "/v1/library/Pixel/tree", g, nil)
	for _, en := range tree.body["entries"].([]any) {
		if en.(map[string]any)["name"] == ".wub" {
			t.Fatal(".wub is listed")
		}
	}
	if r := e.do("GET", "/v1/library/Pixel/tree?path=/.wub", g, nil); r.status != 404 {
		t.Fatalf(".wub browsable: %d", r.status)
	}
	if r := e.do("GET", "/v1/library/Pixel/tree?path=/../../x", g, nil); r.status != 400 && r.status != 404 {
		t.Fatalf("traversal: %d", r.status)
	}
	if r := e.do("GET", "/v1/library/Pixel/tree", x, nil); r.status != 404 {
		t.Fatalf("other user browses: %d", r.status)
	}

	// Download with a range, and a folder as zip.
	req, _ := http.NewRequest("GET", e.srv.URL+"/v1/library/Pixel/download?path=/notes.txt", nil)
	req.Header.Set("Authorization", "Bearer "+g)
	req.Header.Set("Range", "bytes=6-")
	res2, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res2.Body)
	res2.Body.Close()
	if res2.StatusCode != 206 || string(body) != "v2" || !strings.HasPrefix(res2.Header.Get("Content-Disposition"), "attachment") {
		t.Fatalf("range download: %d %q %v", res2.StatusCode, body, res2.Header)
	}
	st, _, zb := e.raw("GET", "/v1/library/Pixel/download?path=/", g, nil)
	zr, err := zip.NewReader(bytes.NewReader(zb), int64(len(zb)))
	if st != 200 || err != nil {
		t.Fatalf("zip: %d %v", st, err)
	}
	for _, f := range zr.File {
		if strings.Contains(f.Name, ".wub") {
			t.Fatalf("zip contains %s", f.Name)
		}
	}
	if len(zr.File) != 3 {
		t.Fatalf("zip files: %d", len(zr.File))
	}

	// Verify job: tamper a file and it is reported.
	os.WriteFile(filepath.Join(dev, "DCIM", "b.jpg"), []byte("bit rot"), 0o600)
	v := e.do("POST", "/v1/jobs", g, map[string]any{"kind": "library_verify"})
	job := e.waitStatus(g, v.body["id"].(string), "succeeded_with_exclusions")
	excl := job["result"].(map[string]any)["exclusions"].([]any)
	if len(excl) != 1 || !strings.Contains(excl[0].(map[string]any)["item"].(string), "b.jpg") {
		t.Fatalf("verify: %v", job["result"])
	}
}

func TestPlainRejectsBadDeviceAndReservedPath(t *testing.T) {
	e, _ := newPlainEnv(t)
	e.addUser("g@example.com", "giulia password 1", false)
	g := e.login("g@example.com", "giulia password 1")
	for _, name := range []string{"../x", ".hidden", "a/b"} {
		if r := e.do("POST", "/v1/uploads", g, map[string]any{"device_name": name, "mode": "plain"}); r.status != 400 {
			t.Fatalf("device %q: %d", name, r.status)
		}
	}
	if r := e.do("POST", "/v1/uploads", g, map[string]any{"mode": "zip"}); r.status != 400 {
		t.Fatalf("bad mode: %d", r.status)
	}
	if r := e.do("POST", "/v1/library/Pixel/plan", g, map[string]any{"files": []map[string]any{{"path": ".wub/x", "size": 1}}}); r.status != 400 {
		t.Fatalf("reserved path planned: %d", r.status)
	}
}

func TestFirstAdminSetup(t *testing.T) {
	e := newEnv(t)
	if r := e.do("GET", "/v1/setup", "", nil); r.body["needs_setup"] != true {
		t.Fatalf("status: %v", r.body)
	}
	if r := e.do("POST", "/v1/setup", "", map[string]string{"email": "a@example.com", "password": "short"}); r.status != 400 {
		t.Fatalf("weak password: %d", r.status)
	}
	r := e.do("POST", "/v1/setup", "", map[string]string{"email": "a@example.com", "password": "admin password 1"})
	if r.status != 200 || r.body["user"].(map[string]any)["is_admin"] != true {
		t.Fatalf("setup: %d %v", r.status, r.body)
	}
	if me := e.do("GET", "/v1/me", r.body["token"].(string), nil); me.status != 200 {
		t.Fatalf("token from setup: %d", me.status)
	}
	if r := e.do("POST", "/v1/setup", "", map[string]string{"email": "b@example.com", "password": "admin password 2"}); r.status != 409 {
		t.Fatalf("second setup: %d", r.status)
	}
	if r := e.do("GET", "/v1/setup", "", nil); r.body["needs_setup"] != false {
		t.Fatalf("status after: %v", r.body)
	}
}

func TestDevicesStorageFilesAndSelection(t *testing.T) {
	e, _ := newPlainEnv(t)
	e.addUser("g@example.com", "giulia password 1", false)
	e.addUser("x@example.com", "other password 1", false)
	g := e.login("g@example.com", "giulia password 1")
	x := e.login("x@example.com", "other password 1")
	e.sendPlain(g, "Pixel", map[string]string{
		"DCIM/IMG_1.jpg": "jpeg!", "WhatsApp/Media/voice.opus": "opus", "Documents/tax.pdf": "pdf", "misc.bin": "b",
	}, false)

	r := e.do("GET", "/v1/devices", g, nil)
	devs := r.body["devices"].([]any)
	if r.status != 200 || len(devs) != 1 {
		t.Fatalf("devices: %d %v", r.status, r.body)
	}
	d := devs[0].(map[string]any)
	if d["name"] != "Pixel" || d["plain_files"].(float64) != 4 || d["last_backup_at"] == nil || d["platform"] != "unknown" {
		t.Fatalf("device: %v", d)
	}
	cats := map[string]float64{}
	for _, c := range d["categories"].([]any) {
		cm := c.(map[string]any)
		cats[cm["category"].(string)] = cm["files"].(float64)
	}
	if cats["media"] != 1 || cats["chats"] != 1 || cats["documents"] != 1 || cats["other"] != 1 {
		t.Fatalf("categories: %v", cats)
	}
	if r := e.do("GET", "/v1/devices", x, nil); len(r.body["devices"].([]any)) != 0 {
		t.Fatalf("other user sees devices: %v", r.body)
	}

	id := d["id"].(string)
	if r := e.do("PATCH", "/v1/devices/"+id, g, map[string]any{"platform": "android", "model": "Pixel 8", "os_version": "Android 15"}); r.status != 204 {
		t.Fatalf("patch: %d %v", r.status, r.body)
	}
	if r := e.do("PATCH", "/v1/devices/"+id, x, map[string]any{"model": "x"}); r.status != 404 {
		t.Fatalf("other user patches: %d", r.status)
	}
	if r := e.do("PATCH", "/v1/devices/"+id, g, map[string]any{"platform": "symbian"}); r.status != 400 {
		t.Fatalf("bad platform: %d", r.status)
	}
	d = e.do("GET", "/v1/devices", g, nil).body["devices"].([]any)[0].(map[string]any)
	if d["model"] != "Pixel 8" || d["platform"] != "android" {
		t.Fatalf("after patch: %v", d)
	}

	st := e.do("GET", "/v1/storage", g, nil)
	if st.status != 200 || st.body["disk_total"].(float64) <= 0 || st.body["used_by_you"].(float64) != 13 {
		t.Fatalf("storage: %v", st.body)
	}

	f := e.do("GET", "/v1/library/Pixel/files?category=media", g, nil)
	if f.body["total"].(float64) != 1 || f.body["files"].([]any)[0].(map[string]any)["path"] != "DCIM/IMG_1.jpg" {
		t.Fatalf("files by category: %v", f.body)
	}
	if f := e.do("GET", "/v1/library/Pixel/files?q=TAX", g, nil); f.body["total"].(float64) != 1 {
		t.Fatalf("search: %v", f.body)
	}
	if f := e.do("GET", "/v1/library/Pixel/files?limit=2&offset=2", g, nil); len(f.body["files"].([]any)) != 2 || f.body["total"].(float64) != 4 {
		t.Fatalf("paging: %v", f.body)
	}

	// Selection as JSON, and as a browser form post.
	sel := e.do("POST", "/v1/library/Pixel/archive", g, map[string]any{"paths": []string{"DCIM/IMG_1.jpg", "Documents/tax.pdf"}})
	// no-referrer would make browsers send "Origin: null" on the form post below.
	if rp := sel.header.Get("Referrer-Policy"); rp != "same-origin" {
		t.Fatalf("referrer policy %q", rp)
	}
	if sel.status != 200 || sel.header.Get("Content-Type") != "application/zip" {
		t.Fatalf("selection: %d %v", sel.status, sel.header)
	}
	req, _ := http.NewRequest("POST", e.srv.URL+"/v1/library/Pixel/archive", strings.NewReader("path=DCIM%2FIMG_1.jpg&path=misc.bin"))
	req.Header.Set("Authorization", "Bearer "+g)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	zb, _ := io.ReadAll(res.Body)
	res.Body.Close()
	zr, err := zip.NewReader(bytes.NewReader(zb), int64(len(zb)))
	if err != nil || len(zr.File) != 2 || zr.File[0].Name != "Pixel/DCIM/IMG_1.jpg" {
		t.Fatalf("form selection: %v %v", err, zr)
	}
	if r := e.do("POST", "/v1/library/Pixel/archive", g, map[string]any{"paths": []string{"../../etc/passwd"}}); r.status != 400 {
		t.Fatalf("traversal in selection: %d", r.status)
	}
	if r := e.do("POST", "/v1/library/Pixel/archive", g, map[string]any{"paths": []string{"nope.txt"}}); r.status != 404 {
		t.Fatalf("unknown file in selection: %d", r.status)
	}
	if r := e.do("POST", "/v1/library/Pixel/archive", x, map[string]any{"paths": []string{"misc.bin"}}); r.status != 404 {
		t.Fatalf("other user's selection: %d", r.status)
	}
}
