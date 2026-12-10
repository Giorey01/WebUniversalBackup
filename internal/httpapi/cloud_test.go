package httpapi

import (
	"context"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/giorey01/webuniversalbackup/internal/jobs"
	"github.com/giorey01/webuniversalbackup/internal/rclone"
	"github.com/giorey01/webuniversalbackup/internal/service"
	"github.com/giorey01/webuniversalbackup/internal/store"
	"github.com/giorey01/webuniversalbackup/internal/vault"
)

// newCloudEnv wires cloud accounts with the given rclone and a "test" provider
// that copies the folder src (rclone's alias backend).
func newCloudEnv(t *testing.T, rc service.Rclone, src string) (*env, string) {
	t.Helper()
	data := t.TempDir()
	libDir := filepath.Join(data, "library")
	v, err := vault.Create(filepath.Join(data, "master.key"))
	if err != nil {
		t.Fatal(err)
	}
	providers := []service.CloudProvider{
		{ID: "test", Label: "Test cloud", Backend: "alias", Params: map[string]string{"remote": src}},
		{ID: "apple", Label: "Apple test", Backend: "iclouddrive",
			Fields: []service.CloudField{{Name: "apple_id", Label: "Apple ID"}, {Name: "password", Label: "Password", Secret: true}}},
	}
	e := newEnvWith(t, envOptions{extra: func(st *store.Store, jm *jobs.Manager, svc *Services, log *slog.Logger) {
		lib := service.NewLibrary(st, libDir, log)
		svc.Library = lib
		svc.Devices = service.NewDevices(st, st, nil, nil, libDir, log, jm)
		clouds := service.NewClouds(service.CloudsDeps{Store: st, Devices: st, Vault: v, Rclone: rc, Jobs: jm,
			Library: lib, TmpDir: filepath.Join(data, "rclone"), Log: log, Providers: providers})
		svc.Clouds = clouds
		jm.RegisterInternal(service.CloudBackupKind, service.CloudBackupJob{Clouds: clouds})
	}})
	return e, libDir
}

func write(t *testing.T, name, content string, mtime time.Time) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(name, mtime, mtime); err != nil {
		t.Fatal(err)
	}
}

func TestCloudBackupWithRclone(t *testing.T) {
	bin, err := exec.LookPath("rclone")
	if err != nil {
		t.Skip("rclone not on PATH")
	}
	src := t.TempDir()
	t0 := time.Date(2026, 5, 1, 10, 0, 0, 0, time.UTC)
	write(t, filepath.Join(src, "Foto", "a.jpg"), "photo a", t0)
	write(t, filepath.Join(src, "notes.txt"), "v1", t0)

	e, libDir := newCloudEnv(t, rclone.Runner{Bin: bin}, src)
	e.addUser("g@example.com", "giulia password 1", false)
	e.addUser("x@example.com", "other password 1", false)
	g := e.login("g@example.com", "giulia password 1")
	x := e.login("x@example.com", "other password 1")

	over := e.do("GET", "/v1/cloud", g, nil)
	if over.status != 200 || over.body["available"] != true {
		t.Fatalf("overview: %d %v", over.status, over.body)
	}
	r := e.do("POST", "/v1/cloud/accounts", g, map[string]any{"name": "Cloud di Giulia", "provider": "test"})
	if r.status != 201 || r.body["question"] != nil {
		t.Fatalf("connect: %d %v", r.status, r.body)
	}
	acct := r.body["account"].(map[string]any)
	if acct["status"] != "ready" {
		t.Fatalf("status: %v", acct)
	}
	id := acct["id"].(string)
	// The same name again, or another user, is refused.
	if r := e.do("POST", "/v1/cloud/accounts", g, map[string]any{"name": "Cloud di Giulia", "provider": "test"}); r.status != 409 {
		t.Fatalf("same name: %d %v", r.status, r.body)
	}
	if r := e.do("POST", "/v1/cloud/accounts/"+id+"/backup", x, nil); r.status != 404 {
		t.Fatalf("other user: %d %v", r.status, r.body)
	}
	if l := e.do("GET", "/v1/cloud", x, nil).body["accounts"].([]any); len(l) != 0 {
		t.Fatalf("other user sees: %v", l)
	}

	backup := func() map[string]any {
		t.Helper()
		r := e.do("POST", "/v1/cloud/accounts/"+id+"/backup", g, nil)
		if r.status != 202 || r.body["kind"] != "cloud_backup" {
			t.Fatalf("backup: %d %v", r.status, r.body)
		}
		return e.waitStatus(g, r.body["id"].(string), "succeeded")["result"].(map[string]any)
	}
	res := backup()
	if res["files_new"].(float64) != 2 {
		t.Fatalf("first backup: %v", res)
	}
	files := e.do("GET", "/v1/library/Cloud%20di%20Giulia/files", g, nil)
	if files.status != 200 || files.body["total"].(float64) != 2 {
		t.Fatalf("files: %d %v", files.status, files.body)
	}

	// A changed and a new file: the old copy is kept as a version.
	write(t, filepath.Join(src, "notes.txt"), "v2 longer", t0.Add(time.Hour))
	write(t, filepath.Join(src, "Foto", "b.jpg"), "photo b", t0)
	res = backup()
	if res["files_new"].(float64) != 1 || res["files_changed"].(float64) != 1 || res["files_unmodified"].(float64) != 1 {
		t.Fatalf("second backup: %v", res)
	}
	entries, _ := os.ReadDir(libDir)
	dev := filepath.Join(libDir, entries[0].Name(), "Cloud di Giulia")
	if b, _ := os.ReadFile(filepath.Join(dev, "notes.txt")); string(b) != "v2 longer" {
		t.Fatalf("current copy: %q", b)
	}
	old, _ := filepath.Glob(filepath.Join(dev, ".wub", "versions", "*", "notes.txt"))
	if len(old) != 1 {
		t.Fatalf("version not kept: %v", old)
	}
	if b, _ := os.ReadFile(old[0]); string(b) != "v1" {
		t.Fatalf("version content: %q", b)
	}
	// The source was not touched.
	if b, _ := os.ReadFile(filepath.Join(src, "Foto", "a.jpg")); string(b) != "photo a" {
		t.Fatalf("source changed: %q", b)
	}
	// The account shows as a device in the archive; disconnecting keeps the files.
	devices := e.do("GET", "/v1/devices", g, nil).body["devices"].([]any)
	if len(devices) != 1 || devices[0].(map[string]any)["model"] != "Test cloud" {
		t.Fatalf("devices: %v", devices)
	}
	if r := e.do("DELETE", "/v1/cloud/accounts/"+id, g, nil); r.status != 204 {
		t.Fatalf("delete: %d %v", r.status, r.body)
	}
	if _, err := os.Stat(filepath.Join(dev, "notes.txt")); err != nil {
		t.Fatalf("files gone after disconnect: %v", err)
	}
	// No config file is left behind.
	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(libDir), "rclone", "*")); len(left) != 0 {
		t.Fatalf("config files left: %v", left)
	}
}

// fakeRclone asks for a two-factor code, then is done.
type fakeRclone struct {
	created map[string]string
	token   bool // asks for a token after the code
}

func (f *fakeRclone) Create(_ context.Context, config, _ string, params map[string]string) (rclone.Step, error) {
	f.created = params
	if params["password"] == "wrong" {
		return rclone.Step{}, &rclone.Error{Op: "config create", ExitCode: 1, Stderr: "Invalid email/password combination."}
	}
	_ = os.WriteFile(config, []byte("[account]\ntype = iclouddrive\n"), 0o600)
	return rclone.Step{State: "2fa", Option: &rclone.Option{Name: "config_2fa", Help: "Two-factor authentication code"}}, nil
}

func (f *fakeRclone) Continue(_ context.Context, config, state, answer string) (rclone.Step, error) {
	if state == "2fa" && answer != "123456" {
		return rclone.Step{State: "2fa", Option: &rclone.Option{Name: "config_2fa"}, Error: "wrong code"}, nil
	}
	if state == "2fa" && answer == "123456" && f.token {
		return rclone.Step{State: "token", Option: &rclone.Option{Name: "config_token"}}, nil
	}
	if state == "token" && answer != "good-token" {
		return rclone.Step{State: "", Error: "Couldn't decode response"}, nil
	}
	_ = os.WriteFile(config, []byte("[account]\ntype = iclouddrive\ntrust_token = secret-token\n"), 0o600)
	return rclone.Step{}, nil
}

func (f *fakeRclone) Copy(context.Context, string, string, rclone.CopyOptions, func(rclone.Stats)) (rclone.CopyResult, error) {
	return rclone.CopyResult{}, nil
}

func TestCloudConnectQuestions(t *testing.T) {
	fake := &fakeRclone{}
	e, _ := newCloudEnv(t, fake, t.TempDir())
	e.addUser("g@example.com", "giulia password 1", false)
	g := e.login("g@example.com", "giulia password 1")

	if r := e.do("POST", "/v1/cloud/accounts", g, map[string]any{"name": "iCloud", "provider": "apple", "fields": map[string]string{"apple_id": "g@icloud.com"}}); r.status != 400 {
		t.Fatalf("missing password: %d %v", r.status, r.body)
	}
	if r := e.do("POST", "/v1/cloud/accounts", g, map[string]any{"name": "iCloud", "provider": "apple",
		"fields": map[string]string{"apple_id": "g@icloud.com", "password": "wrong"}}); r.status != 400 || r.body["error"].(map[string]any)["code"] != "cloud_connect_failed" {
		t.Fatalf("wrong password: %d %v", r.status, r.body)
	}
	// A refused connection leaves no account.
	if l := e.do("GET", "/v1/cloud", g, nil).body["accounts"].([]any); len(l) != 0 {
		t.Fatalf("accounts after failure: %v", l)
	}
	r := e.do("POST", "/v1/cloud/accounts", g, map[string]any{"name": "iCloud", "provider": "apple",
		"fields": map[string]string{"apple_id": "g@icloud.com", "password": "right"}})
	if r.status != 201 || r.body["question"].(map[string]any)["name"] != "config_2fa" || r.body["account"].(map[string]any)["status"] != "connecting" {
		t.Fatalf("connect: %d %v", r.status, r.body)
	}
	id := r.body["account"].(map[string]any)["id"].(string)
	if b := e.do("POST", "/v1/cloud/accounts/"+id+"/backup", g, nil); b.status != 409 {
		t.Fatalf("backup before connected: %d %v", b.status, b.body)
	}
	a := e.do("POST", "/v1/cloud/accounts/"+id+"/answer", g, map[string]any{"answer": "000000"})
	if a.status != 200 || a.body["error"] != "wrong code" || a.body["question"] == nil {
		t.Fatalf("wrong code: %d %v", a.status, a.body)
	}
	a = e.do("POST", "/v1/cloud/accounts/"+id+"/answer", g, map[string]any{"answer": "123456"})
	if a.status != 200 || a.body["question"] != nil || a.body["account"].(map[string]any)["status"] != "ready" {
		t.Fatalf("right code: %d %v", a.status, a.body)
	}
	if a := e.do("POST", "/v1/cloud/accounts/"+id+"/answer", g, map[string]any{"answer": "x"}); a.status != 409 {
		t.Fatalf("answer when ready: %d %v", a.status, a.body)
	}
	// The token is stored sealed, never in clear.
	me := e.do("GET", "/v1/me", g, nil).body
	sealed, _, err := e.store.CloudConfig(context.Background(), me["id"].(string), id)
	if err != nil {
		t.Fatal(err)
	}
	if len(sealed) == 0 || containsBytes(sealed, "secret-token") {
		t.Fatalf("config not sealed")
	}
}

func TestCloudRefusedAnswerAsksAgain(t *testing.T) {
	e, _ := newCloudEnv(t, &fakeRclone{token: true}, t.TempDir())
	e.addUser("g@example.com", "giulia password 1", false)
	g := e.login("g@example.com", "giulia password 1")
	r := e.do("POST", "/v1/cloud/accounts", g, map[string]any{"name": "iCloud", "provider": "apple",
		"fields": map[string]string{"apple_id": "g@icloud.com", "password": "right"}})
	id := r.body["account"].(map[string]any)["id"].(string)
	a := e.do("POST", "/v1/cloud/accounts/"+id+"/answer", g, map[string]any{"answer": "123456"})
	if a.body["question"].(map[string]any)["name"] != "config_token" {
		t.Fatalf("token question: %v", a.body)
	}
	// rclone refuses the token without a new question: still connecting, same state.
	a = e.do("POST", "/v1/cloud/accounts/"+id+"/answer", g, map[string]any{"answer": "bad"})
	if a.status != 200 || a.body["error"] != "Couldn't decode response" || a.body["account"].(map[string]any)["status"] != "connecting" {
		t.Fatalf("bad token: %d %v", a.status, a.body)
	}
	a = e.do("POST", "/v1/cloud/accounts/"+id+"/answer", g, map[string]any{"answer": "good-token"})
	if a.status != 200 || a.body["account"].(map[string]any)["status"] != "ready" {
		t.Fatalf("good token: %d %v", a.status, a.body)
	}
}

func containsBytes(b []byte, s string) bool {
	for i := 0; i+len(s) <= len(b); i++ {
		if string(b[i:i+len(s)]) == s {
			return true
		}
	}
	return false
}
