package httpapi

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/giorey01/webuniversalbackup/internal/jobs"
	"github.com/giorey01/webuniversalbackup/internal/service"
	"github.com/giorey01/webuniversalbackup/internal/store"
)

type fakePairings struct{}

func (fakePairings) StartQR(_ context.Context, userID string) service.PairingInfo {
	return service.PairingInfo{ID: "p-" + userID, QR: "WIFI:T:ADB;S:wub-x;P:secret;;", Status: "waiting", ExpiresAt: time.Now().Add(time.Minute)}
}
func (fakePairings) WithCode(_ context.Context, userID, host string, port int, code string) service.PairingInfo {
	return service.PairingInfo{ID: "c-" + userID, Status: "paired", ExpiresAt: time.Now()}
}
func (fakePairings) Get(userID, id string) (service.PairingInfo, bool) {
	return service.PairingInfo{ID: id, Status: "waiting"}, id == "p-"+userID
}

func newLiveEnv(t *testing.T, ttl time.Duration, wifi service.PairingEngine, agentDir string) *env {
	data := t.TempDir()
	return newEnvWith(t, envOptions{extra: func(st *store.Store, jm *jobs.Manager, svc *Services, log *slog.Logger) {
		uploads := service.NewUploads(st, jm, service.UploadsConfig{StagingDir: filepath.Join(data, "staging"), MaxFileSize: 1 << 20, TTL: 1 << 40}, log)
		lib := service.NewLibrary(st, filepath.Join(data, "library"), log)
		svc.Uploads, svc.Library = uploads, lib
		svc.Devices = service.NewDevices(st, st, nil, nil, filepath.Join(data, "library"), log, nil)
		jm.RegisterInternal(service.UploadBackupKind, service.UploadBackupJob{Uploads: uploads, Library: lib})
		svc.Presence = service.NewPresence(st, ttl)
		reason := ""
		if wifi == nil {
			reason = "no adb here"
		}
		svc.WiFi = service.NewAndroidWiFi(wifi, reason)
		svc.Agents = AgentDownloads(agentDir)
	}})
}

func pixel(serial string, state string) map[string]any {
	return map[string]any{"serial": serial, "platform": "android", "name": "Pixel di Giulia", "model": "Pixel 8",
		"os_version": "Android 15", "connection": "usb", "state": state, "battery": 81, "charging": true,
		"storage_total": 128_000_000_000, "storage_free": 64_000_000_000}
}

func TestLiveDetectionLinksPhonesToDevices(t *testing.T) {
	e := newLiveEnv(t, 300*time.Millisecond, nil, "")
	e.addUser("g@example.com", "giulia password 1", false)
	e.addUser("x@example.com", "other password 1", false)
	g := e.login("g@example.com", "giulia password 1")
	x := e.login("x@example.com", "other password 1")

	// A user without devices: the first phone seen gets a device of its own.
	report := map[string]any{"source": "agent", "reporter": "PC-di-Joji", "sightings": []any{pixel("SER1", "ready")}}
	if r := e.do("POST", "/v1/live/sightings", g, report); r.status != 204 {
		t.Fatalf("report: %d %v", r.status, r.body)
	}
	live := e.do("GET", "/v1/live", g, nil)
	devs := live.body["devices"].([]any)
	if len(devs) != 1 {
		t.Fatalf("live: %v", live.body)
	}
	d := devs[0].(map[string]any)
	if d["device_id"] == nil || d["reporter"] != "PC-di-Joji" || d["battery"].(float64) != 81 || d["source"] != "agent" {
		t.Fatalf("live device: %v", d)
	}
	if live.body["wifi"].(map[string]any)["available"] != false {
		t.Fatalf("wifi: %v", live.body["wifi"])
	}
	list := e.do("GET", "/v1/devices", g, nil).body["devices"].([]any)
	if len(list) != 1 || list[0].(map[string]any)["name"] != "Pixel di Giulia" || list[0].(map[string]any)["serial"] != "SER1" ||
		list[0].(map[string]any)["model"] != "Pixel 8" {
		t.Fatalf("auto device: %v", list)
	}
	if r := e.do("GET", "/v1/live", x, nil); len(r.body["devices"].([]any)) != 0 {
		t.Fatalf("another user sees the phone: %v", r.body)
	}

	// A user with a device not tied to a phone: the phone waits to be linked.
	e.sendPlain(x, "Telefono", map[string]string{"a.txt": "a"}, false)
	if r := e.do("POST", "/v1/live/sightings", x, map[string]any{"source": "browser", "reporter": "Chrome",
		"sightings": []any{pixel("SER2", "ready")}}); r.status != 204 {
		t.Fatalf("report x: %d %v", r.status, r.body)
	}
	d = e.do("GET", "/v1/live", x, nil).body["devices"].([]any)[0].(map[string]any)
	if d["device_id"] != nil {
		t.Fatalf("should wait for the user: %v", d)
	}
	mine := e.do("GET", "/v1/devices", x, nil).body["devices"].([]any)[0].(map[string]any)
	if r := e.do("POST", "/v1/live/link", g, map[string]any{"serial": "SER2", "device_id": mine["id"]}); r.status != 404 {
		t.Fatalf("other user links: %d", r.status)
	}
	if r := e.do("POST", "/v1/live/link", x, map[string]any{"serial": "SER2", "device_id": mine["id"]}); r.status != 200 || r.body["name"] != "Telefono" {
		t.Fatalf("link: %d %v", r.status, r.body)
	}
	mine = e.do("GET", "/v1/devices", x, nil).body["devices"].([]any)[0].(map[string]any)
	if mine["serial"] != "SER2" || mine["platform"] != "android" || mine["model"] != "Pixel 8" {
		t.Fatalf("linked device: %v", mine)
	}
	if r := e.do("POST", "/v1/live/link", x, map[string]any{"serial": "SER2"}); r.status != 409 {
		t.Fatalf("link twice: %d", r.status)
	}

	// Clients cannot pose as the server; bad sightings are refused.
	if r := e.do("POST", "/v1/live/sightings", g, map[string]any{"source": "server", "reporter": "x", "sightings": []any{}}); r.status != 400 {
		t.Fatalf("server source: %d", r.status)
	}
	bad := pixel("bad serial/..", "ready")
	if r := e.do("POST", "/v1/live/sightings", g, map[string]any{"source": "agent", "reporter": "PC", "sightings": []any{bad}}); r.status != 400 {
		t.Fatalf("bad serial: %d", r.status)
	}
	// An unauthorized phone shows up but gets no device.
	e.do("POST", "/v1/live/sightings", g, map[string]any{"source": "agent", "reporter": "PC-2", "sightings": []any{pixel("SER9", "unauthorized")}})
	if n := len(e.do("GET", "/v1/devices", g, nil).body["devices"].([]any)); n != 1 {
		t.Fatalf("unauthorized phone created a device: %d", n)
	}

	// Reports expire: an unplugged phone disappears.
	time.Sleep(400 * time.Millisecond)
	if r := e.do("GET", "/v1/live", g, nil); len(r.body["devices"].([]any)) != 0 || len(r.body["reporters"].([]any)) != 0 {
		t.Fatalf("after ttl: %v", r.body)
	}
}

func TestAndroidPairingAndAgentDownloads(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "wub-agent-linux-amd64"), []byte("agent!"), 0o644); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(dir, "secret.txt"), []byte("no"), 0o644)
	e := newLiveEnv(t, time.Minute, fakePairings{}, dir)
	e.addUser("g@example.com", "giulia password 1", false)
	g := e.login("g@example.com", "giulia password 1")

	r := e.do("POST", "/v1/android/pairings", g, nil)
	if r.status != 201 || r.body["qr"] != "WIFI:T:ADB;S:wub-x;P:secret;;" || r.body["status"] != "waiting" {
		t.Fatalf("start: %d %v", r.status, r.body)
	}
	if r := e.do("GET", "/v1/android/pairings/"+r.body["id"].(string), g, nil); r.status != 200 {
		t.Fatalf("get: %d", r.status)
	}
	if r := e.do("GET", "/v1/android/pairings/p-someone-else", g, nil); r.status != 404 {
		t.Fatalf("other pairing: %d", r.status)
	}
	if r := e.do("POST", "/v1/android/pairings/code", g, map[string]any{"host": "8.8.8.8", "port": 5555, "code": "123456"}); r.status != 400 {
		t.Fatalf("public address accepted: %d", r.status)
	}
	if r := e.do("POST", "/v1/android/pairings/code", g, map[string]any{"host": "192.168.1.23", "port": 37145, "code": "12a456"}); r.status != 400 {
		t.Fatalf("bad code accepted: %d", r.status)
	}
	if r := e.do("POST", "/v1/android/pairings/code", g, map[string]any{"host": "192.168.1.23", "port": 37145, "code": "123456"}); r.status != 200 || r.body["status"] != "paired" {
		t.Fatalf("code: %d %v", r.status, r.body)
	}

	l := e.do("GET", "/v1/agent/downloads", g, nil)
	if dl := l.body["downloads"].([]any); len(dl) != 1 || dl[0].(map[string]any)["os"] != "linux" {
		t.Fatalf("downloads: %v", l.body)
	}
	if st, _, b := e.raw("GET", "/v1/agent/downloads/wub-agent-linux-amd64", g, nil); st != 200 || string(b) != "agent!" {
		t.Fatalf("download: %d %q", st, b)
	}
	if st, _, _ := e.raw("GET", "/v1/agent/downloads/secret.txt", g, nil); st != 404 {
		t.Fatalf("other file served: %d", st)
	}
	if st, _, _ := e.raw("GET", "/v1/agent/downloads/wub-agent-linux-amd64", "", nil); st != 401 {
		t.Fatalf("download without sign-in: %d", st)
	}
}

func TestAndroidPairingUnavailable(t *testing.T) {
	e := newLiveEnv(t, time.Minute, nil, "")
	e.addUser("g@example.com", "giulia password 1", false)
	g := e.login("g@example.com", "giulia password 1")
	if r := e.do("POST", "/v1/android/pairings", g, nil); r.status != 409 || r.body["error"].(map[string]any)["code"] != "wifi_detection_unavailable" {
		t.Fatalf("unavailable: %d %v", r.status, r.body)
	}
}

func TestDeviceBackupPrefs(t *testing.T) {
	e := newLiveEnv(t, time.Minute, nil, "")
	e.addUser("g@example.com", "giulia password 1", false)
	g := e.login("g@example.com", "giulia password 1")
	e.sendPlain(g, "Pixel", map[string]string{"a.txt": "a"}, false)
	d := e.do("GET", "/v1/devices", g, nil).body["devices"].([]any)[0].(map[string]any)
	if _, ok := d["backup_prefs"]; ok {
		t.Fatalf("prefs before any choice: %v", d)
	}
	id := d["id"].(string)
	prefs := map[string]any{"sections": []string{"photos", "downloads"}, "mode": "plain", "photos": "date"}
	if r := e.do("PATCH", "/v1/devices/"+id, g, map[string]any{"backup_prefs": prefs}); r.status != 204 {
		t.Fatalf("save: %d %v", r.status, r.body)
	}
	d = e.do("GET", "/v1/devices", g, nil).body["devices"].([]any)[0].(map[string]any)
	got := d["backup_prefs"].(map[string]any)
	if got["photos"] != "date" || got["mode"] != "plain" || len(got["sections"].([]any)) != 2 {
		t.Fatalf("saved prefs: %v", got)
	}
	for _, bad := range []map[string]any{
		{"sections": []string{"photos", "photos"}, "mode": "plain", "photos": "date"},
		{"sections": []string{"apps"}, "mode": "plain", "photos": "date"},
		{"sections": []string{}, "mode": "zip", "photos": "date"},
		{"sections": []string{}, "mode": "plain", "photos": "random"},
	} {
		if r := e.do("PATCH", "/v1/devices/"+id, g, map[string]any{"backup_prefs": bad}); r.status != 400 {
			t.Fatalf("bad prefs %v accepted: %d", bad, r.status)
		}
	}
	// Changing the model keeps the prefs.
	e.do("PATCH", "/v1/devices/"+id, g, map[string]any{"model": "Pixel 8"})
	d = e.do("GET", "/v1/devices", g, nil).body["devices"].([]any)[0].(map[string]any)
	if d["backup_prefs"].(map[string]any)["photos"] != "date" || d["model"] != "Pixel 8" {
		t.Fatalf("after model change: %v", d)
	}
}
