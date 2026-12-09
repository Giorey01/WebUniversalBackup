package httpapi

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/giorey01/webuniversalbackup/internal/domain"
	"github.com/giorey01/webuniversalbackup/internal/jobs"
	"github.com/giorey01/webuniversalbackup/internal/service"
	"github.com/giorey01/webuniversalbackup/internal/store"
	"github.com/giorey01/webuniversalbackup/internal/vault"
)

// newBackupEnv wires the backup services over a temporary data directory.
// It needs restic; without it the test is skipped.
func newBackupEnv(t *testing.T) *env {
	t.Helper()
	bin, err := exec.LookPath("restic")
	if err != nil {
		t.Skip("restic not installed; integration test skipped")
	}
	data := t.TempDir()
	return newEnvWith(t, envOptions{extra: func(st *store.Store, jm *jobs.Manager, svc *Services, log *slog.Logger) {
		v, err := vault.Create(filepath.Join(data, "master.key"))
		if err != nil {
			t.Fatal(err)
		}
		repos := service.NewRepositories(st, v, service.ResticOpener(bin, filepath.Join(data, "cache")), filepath.Join(data, "repos"))
		uploads := service.NewUploads(st, jm, service.UploadsConfig{
			StagingDir: filepath.Join(data, "staging"), MaxFileSize: 100, TTL: 1 << 40,
		}, log)
		svc.Uploads, svc.Snapshots = uploads, service.NewSnapshots(repos)
		jm.Register("repo_maintenance", service.MaintenanceJob{Repos: repos})
		jm.RegisterInternal(service.UploadBackupKind, service.UploadBackupJob{Uploads: uploads, Repos: repos})
	}})
}

// raw sends a request with a non-JSON body and returns status and body.
func (e *env) raw(method, path, token string, body []byte) (int, http.Header, []byte) {
	e.t.Helper()
	req, _ := http.NewRequest(method, e.srv.URL+path, bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/octet-stream")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer res.Body.Close()
	out, _ := io.ReadAll(res.Body)
	return res.StatusCode, res.Header, out
}

func TestUploadBackupBrowseDownload(t *testing.T) {
	e := newBackupEnv(t)
	e.addUser("g@example.com", "giulia password 1", false)
	e.addUser("x@example.com", "other password 1", false)
	g := e.login("g@example.com", "giulia password 1")
	x := e.login("x@example.com", "other password 1")

	// Nothing backed up yet: an empty list, not an error.
	if r := e.do("GET", "/v1/snapshots", g, nil); r.status != 200 || len(r.body["snapshots"].([]any)) != 0 {
		t.Fatalf("empty snapshots: %d %v", r.status, r.body)
	}

	r := e.do("POST", "/v1/uploads", g, map[string]any{"device_name": "Giulia's iPhone"})
	if r.status != 201 {
		t.Fatalf("create upload: %d %v", r.status, r.body)
	}
	up := r.body["id"].(string)
	base := "/v1/uploads/" + up

	addFile := func(path string, size int) (int, map[string]any) {
		r := e.do("POST", base+"/files", g, map[string]any{"path": path, "size": size, "modified_at": "2025-06-01T10:00:00Z"})
		return r.status, r.body
	}
	status, a := addFile("DCIM/a.jpg", 10)
	if status != 201 || a["status"] != "pending" {
		t.Fatalf("add a: %d %v", status, a)
	}
	aID := a["id"].(string)

	for _, bad := range []string{"/abs.jpg", "../up.jpg", "DCIM//x.jpg", "DCIM/./x.jpg", "", "a\x00b"} {
		if s, body := addFile(bad, 1); s != 400 {
			t.Fatalf("path %q accepted: %d %v", bad, s, body)
		}
	}
	if s, _ := addFile("DCIM/a.jpg", 1); s != 409 {
		t.Fatalf("duplicate path: %d", s)
	}
	if s, _ := addFile("DCIM", 1); s != 409 {
		t.Fatalf("file over a folder: %d", s)
	}
	if s, _ := addFile("DCIM/a.jpg/inside", 1); s != 409 {
		t.Fatalf("folder over a file: %d", s)
	}
	if s, big := addFile("Movies/huge.mov", 1000); s != 201 || big["status"] != "rejected" {
		t.Fatalf("over the size limit: %d %v", s, big)
	}
	if s, empty := addFile("Notes/empty.txt", 0); s != 201 || empty["status"] != "complete" {
		t.Fatalf("empty file: %d %v", s, empty)
	}
	_, b := addFile("DCIM/b.jpg", 10)
	bID := b["id"].(string)

	// Another user cannot touch this upload.
	if r := e.do("GET", base, x, nil); r.status != 404 {
		t.Fatalf("other user reads upload: %d", r.status)
	}
	if s, _, _ := e.raw("PUT", base+"/files/"+aID+"?offset=0", x, []byte("12345")); s != 404 {
		t.Fatalf("other user writes: %d", s)
	}

	// Resumable chunks.
	if s, _, body := e.raw("PUT", base+"/files/"+aID+"?offset=0", g, []byte("01234")); s != 200 || !strings.Contains(string(body), `"received":5`) {
		t.Fatalf("chunk 1: %d %s", s, body)
	}
	if s, _, body := e.raw("PUT", base+"/files/"+aID+"?offset=0", g, []byte("01234")); s != 409 || !strings.Contains(string(body), "offset_mismatch") {
		t.Fatalf("wrong offset: %d %s", s, body)
	}
	if s, _, _ := e.raw("PUT", base+"/files/"+aID+"?offset=5", g, []byte("56789-too-long")); s != 413 {
		t.Fatalf("past the declared size: %d", s)
	}
	if s, _, body := e.raw("PUT", base+"/files/"+aID+"?offset=5", g, []byte("56789")); s != 200 || !strings.Contains(string(body), `"status":"complete"`) {
		t.Fatalf("chunk 2: %d %s", s, body)
	}
	e.raw("PUT", base+"/files/"+bID+"?offset=0", g, []byte("abc")) // b stays incomplete

	r = e.do("GET", base, g, nil)
	if len(r.body["files"].([]any)) != 4 {
		t.Fatalf("upload files: %v", r.body)
	}

	// Commit: a backup with exclusions for b (incomplete) and huge.mov (refused).
	r = e.do("POST", base+"/commit", g, nil)
	if r.status != 202 {
		t.Fatalf("commit: %d %v", r.status, r.body)
	}
	jobID := r.body["id"].(string)
	if r := e.do("POST", base+"/commit", g, nil); r.body["id"] != jobID {
		t.Fatalf("second commit started another job: %v", r.body)
	}
	if s, _ := addFile("late.jpg", 1); s != 409 {
		t.Fatalf("file added after commit: %d", s)
	}
	job := e.waitStatus(g, jobID, domain.JobSucceededWithExclusions)
	result := job["result"].(map[string]any)
	excl := result["exclusions"].([]any)
	items := map[string]bool{}
	for _, x := range excl {
		items[x.(map[string]any)["item"].(string)] = true
	}
	if len(excl) != 2 || !items["/DCIM/b.jpg"] || !items["/Movies/huge.mov"] {
		t.Fatalf("exclusions: %v", excl)
	}
	snap := result["snapshot_id"].(string)
	if r := e.do("GET", base, g, nil); r.body["status"] != "done" {
		t.Fatalf("upload after backup: %v", r.body["status"])
	}

	// Browse and download.
	r = e.do("GET", "/v1/snapshots", g, nil)
	list := r.body["snapshots"].([]any)
	if len(list) != 1 || list[0].(map[string]any)["device"] != "Giulia's iPhone" {
		t.Fatalf("snapshots: %v", r.body)
	}
	if r := e.do("GET", "/v1/snapshots", x, nil); len(r.body["snapshots"].([]any)) != 0 {
		t.Fatalf("other user sees snapshots: %v", r.body)
	}
	r = e.do("GET", "/v1/snapshots/"+snap+"/tree?path=/DCIM", g, nil)
	entries := r.body["entries"].([]any)
	if r.status != 200 || len(entries) != 1 || entries[0].(map[string]any)["name"] != "a.jpg" {
		t.Fatalf("tree: %d %v", r.status, r.body)
	}
	if mt := entries[0].(map[string]any)["mtime"].(string); !strings.HasPrefix(mt, "2025-06-01T10:00:00") {
		t.Fatalf("modification time not kept: %s", mt)
	}
	if r := e.do("GET", "/v1/snapshots/"+snap+"/tree?path=/nope", g, nil); r.status != 404 {
		t.Fatalf("missing path: %d", r.status)
	}
	if r := e.do("GET", "/v1/snapshots/"+snap+"/tree", x, nil); r.status != 404 {
		t.Fatalf("other user browses: %d", r.status)
	}
	s, h, body := e.raw("GET", "/v1/snapshots/"+snap+"/download?path="+url.QueryEscape("/DCIM/a.jpg"), g, nil)
	if s != 200 || string(body) != "0123456789" || !strings.HasPrefix(h.Get("Content-Disposition"), "attachment") {
		t.Fatalf("download file: %d %q %v", s, body, h)
	}
	s, _, body = e.raw("GET", "/v1/snapshots/"+snap+"/download?path=/", g, nil)
	zr, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
	if s != 200 || err != nil {
		t.Fatalf("download zip: %d %v", s, err)
	}
	names := map[string]bool{}
	for _, f := range zr.File {
		names[f.Name] = true
	}
	if !names["DCIM/a.jpg"] || !names["Notes/empty.txt"] || names["DCIM/b.jpg"] {
		t.Fatalf("zip entries: %v", names)
	}

	// Delete, then maintenance frees the space.
	if r := e.do("DELETE", "/v1/snapshots/"+snap, x, nil); r.status != 404 {
		t.Fatalf("other user deletes: %d", r.status)
	}
	if r := e.do("DELETE", "/v1/snapshots/"+snap, g, nil); r.status != 204 {
		t.Fatalf("delete: %d %v", r.status, r.body)
	}
	r = e.do("POST", "/v1/jobs", g, map[string]any{"kind": "repo_maintenance", "params": map[string]any{"prune": true, "read_data_percent": 100}})
	if r.status != 202 {
		t.Fatalf("maintenance: %d %v", r.status, r.body)
	}
	e.waitStatus(g, r.body["id"].(string), domain.JobSucceeded)
}

func TestInternalJobKindsAreNotPublic(t *testing.T) {
	e := newBackupEnv(t)
	e.addUser("g@example.com", "giulia password 1", false)
	g := e.login("g@example.com", "giulia password 1")
	params, _ := json.Marshal(map[string]string{"upload_id": "x"})
	r := e.do("POST", "/v1/jobs", g, map[string]any{"kind": service.UploadBackupKind, "params": json.RawMessage(params)})
	if r.status != 400 || r.body["error"].(map[string]any)["code"] != "unknown_kind" {
		t.Fatalf("internal kind started by a client: %d %v", r.status, r.body)
	}
}

func TestFailedBackupReopensUpload(t *testing.T) {
	e := newBackupEnv(t)
	e.addUser("g@example.com", "giulia password 1", false)
	g := e.login("g@example.com", "giulia password 1")
	up := e.do("POST", "/v1/uploads", g, map[string]any{}).body["id"].(string)
	e.do("POST", "/v1/uploads/"+up+"/files", g, map[string]any{"path": "a.jpg", "size": 5}) // never sent
	job := e.do("POST", "/v1/uploads/"+up+"/commit", g, nil).body["id"].(string)
	j := e.waitStatus(g, job, domain.JobFailed)
	if !strings.Contains(j["error"].(string), "nothing was backed up") {
		t.Fatalf("error: %v", j["error"])
	}
	if r := e.do("GET", "/v1/uploads/"+up, g, nil); r.body["status"] != "open" {
		t.Fatalf("upload not reopened: %v", r.body["status"])
	}
}

func TestEncryptedDryRunStoresNothing(t *testing.T) {
	e := newBackupEnv(t)
	e.addUser("g@example.com", "giulia password 1", false)
	g := e.login("g@example.com", "giulia password 1")
	up := e.do("POST", "/v1/uploads", g, map[string]any{"device_name": "Pixel"}).body["id"].(string)
	f := e.do("POST", "/v1/uploads/"+up+"/files", g, map[string]any{"path": "a.txt", "size": 5})
	e.raw("PUT", "/v1/uploads/"+up+"/files/"+f.body["id"].(string)+"?offset=0", g, []byte("hello"))
	c := e.do("POST", "/v1/uploads/"+up+"/commit", g, map[string]any{"dry_run": true})
	job := e.waitStatus(g, c.body["id"].(string), "succeeded")
	if res := job["result"].(map[string]any); res["dry_run"] != true || res["files_new"].(float64) != 1 {
		t.Fatalf("dry run: %v", res)
	}
	if r := e.do("GET", "/v1/snapshots", g, nil); len(r.body["snapshots"].([]any)) != 0 {
		t.Fatalf("dry run made a snapshot: %v", r.body)
	}
	// The upload is still open and can be committed for real.
	c = e.do("POST", "/v1/uploads/"+up+"/commit", g, nil)
	e.waitStatus(g, c.body["id"].(string), "succeeded")
	if r := e.do("GET", "/v1/snapshots", g, nil); len(r.body["snapshots"].([]any)) != 1 {
		t.Fatalf("real backup: %v", r.body)
	}
}
