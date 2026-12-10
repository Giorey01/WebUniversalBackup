package httpapi

import (
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/giorey01/webuniversalbackup/internal/jobs"
	"github.com/giorey01/webuniversalbackup/internal/service"
	"github.com/giorey01/webuniversalbackup/internal/store"
)

// newEraseEnv is newPlainEnv with device_erase registered (plain copies only: no restic).
func newEraseEnv(t *testing.T) (*env, string) {
	t.Helper()
	data := t.TempDir()
	libDir := filepath.Join(data, "library")
	e := newEnvWith(t, envOptions{extra: func(st *store.Store, jm *jobs.Manager, svc *Services, log *slog.Logger) {
		uploads := service.NewUploads(st, jm, service.UploadsConfig{
			StagingDir: filepath.Join(data, "staging"), MaxFileSize: 1 << 20, TTL: 1 << 40,
		}, log)
		lib := service.NewLibrary(st, libDir, log)
		svc.Uploads, svc.Library = uploads, lib
		svc.Devices = service.NewDevices(st, st, nil, nil, libDir, log, jm)
		jm.RegisterInternal(service.UploadBackupKind, service.UploadBackupJob{Uploads: uploads, Library: lib})
		jm.RegisterInternal(service.DeviceEraseKind, service.DeviceEraseJob{Devices: st, Library: lib})
	}})
	return e, libDir
}

func TestDeleteLibraryFiles(t *testing.T) {
	e, libDir := newEraseEnv(t)
	e.addUser("g@example.com", "giulia password 1", false)
	e.addUser("x@example.com", "other password 1", false)
	g := e.login("g@example.com", "giulia password 1")
	x := e.login("x@example.com", "other password 1")

	e.sendPlain(g, "Pixel", map[string]string{"Foto/a.jpg": "a", "Foto/Album/b.jpg": "bb", "notes.txt": "hello"}, false)
	e.sendPlain(g, "Pixel", map[string]string{"notes.txt": "hello v2"}, false) // keeps a version

	// Another user cannot delete it.
	if r := e.do("POST", "/v1/library/Pixel/delete", x, map[string]any{"paths": []string{"Foto"}}); r.status != 404 {
		t.Fatalf("other user: %d %v", r.status, r.body)
	}
	for _, bad := range []string{".wub", "/", ".wub/MANIFEST.sha256"} {
		if r := e.do("POST", "/v1/library/Pixel/delete", g, map[string]any{"paths": []string{bad}}); r.status != 400 {
			t.Fatalf("delete %q: %d %v", bad, r.status, r.body)
		}
	}
	if r := e.do("POST", "/v1/library/Pixel/delete", g, map[string]any{"paths": []string{"missing"}}); r.status != 404 {
		t.Fatalf("missing path: %d %v", r.status, r.body)
	}

	r := e.do("POST", "/v1/library/Pixel/delete", g, map[string]any{"paths": []string{"Foto", "notes.txt"}})
	if r.status != 200 || r.body["files"].(float64) != 3 || r.body["bytes"].(float64) != 1+2+8 {
		t.Fatalf("delete: %d %v", r.status, r.body)
	}
	entries, _ := os.ReadDir(libDir)
	dev := filepath.Join(libDir, entries[0].Name(), "Pixel")
	if _, err := os.Stat(filepath.Join(dev, "Foto")); !os.IsNotExist(err) {
		t.Fatalf("folder still there: %v", err)
	}
	if v, _ := filepath.Glob(filepath.Join(dev, ".wub", "versions", "notes.*")); len(v) != 0 {
		t.Fatalf("versions still there: %v", v)
	}
	if m, _ := os.ReadFile(filepath.Join(dev, ".wub", "MANIFEST.sha256")); len(m) != 0 {
		t.Fatalf("manifest not rewritten: %q", m)
	}
	if f := e.do("GET", "/v1/library/Pixel/files", g, nil); f.body["total"].(float64) != 0 {
		t.Fatalf("files left: %v", f.body)
	}
	// Sent again, the files are new: nothing remembers them.
	if res := e.sendPlain(g, "Pixel", map[string]string{"Foto/a.jpg": "a"}, false); res["files_new"].(float64) != 1 {
		t.Fatalf("after delete: %v", res)
	}
}

func TestEraseDevice(t *testing.T) {
	e, libDir := newEraseEnv(t)
	e.addUser("g@example.com", "giulia password 1", false)
	e.addUser("x@example.com", "other password 1", false)
	g := e.login("g@example.com", "giulia password 1")
	x := e.login("x@example.com", "other password 1")
	e.sendPlain(g, "Pixel", map[string]string{"a.jpg": "a", "b.jpg": "bb"}, false)
	e.sendPlain(g, "Tablet", map[string]string{"c.jpg": "c"}, false)

	devices := e.do("GET", "/v1/devices", g, nil).body["devices"].([]any)
	var id string
	for _, d := range devices {
		if d.(map[string]any)["name"] == "Pixel" {
			id = d.(map[string]any)["id"].(string)
		}
	}
	if r := e.do("POST", "/v1/devices/"+id+"/erase", x, map[string]any{"plain": true}); r.status != 404 {
		t.Fatalf("other user: %d %v", r.status, r.body)
	}
	if r := e.do("POST", "/v1/devices/"+id+"/erase", g, map[string]any{}); r.status != 400 {
		t.Fatalf("nothing chosen: %d %v", r.status, r.body)
	}
	if r := e.do("POST", "/v1/devices/"+id+"/erase", g, map[string]any{"plain": true, "forget": true}); r.status != 400 {
		t.Fatalf("forget without encrypted: %d %v", r.status, r.body)
	}
	r := e.do("POST", "/v1/devices/"+id+"/erase", g, map[string]any{"plain": true, "encrypted": true, "forget": true})
	if r.status != 202 || r.body["kind"] != "device_erase" {
		t.Fatalf("erase: %d %v", r.status, r.body)
	}
	job := e.waitStatus(g, r.body["id"].(string), "succeeded")
	res := job["result"].(map[string]any)
	if res["plain_files"].(float64) != 2 || res["forgotten"] != true {
		t.Fatalf("result: %v", res)
	}
	entries, _ := os.ReadDir(libDir)
	user := filepath.Join(libDir, entries[0].Name())
	if _, err := os.Stat(filepath.Join(user, "Pixel")); !os.IsNotExist(err) {
		t.Fatalf("Pixel folder still there: %v", err)
	}
	if _, err := os.Stat(filepath.Join(user, "Tablet", "c.jpg")); err != nil {
		t.Fatalf("other device touched: %v", err)
	}
	left := e.do("GET", "/v1/devices", g, nil).body["devices"].([]any)
	if len(left) != 1 || left[0].(map[string]any)["name"] != "Tablet" {
		t.Fatalf("devices: %v", left)
	}
}
