package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/jpeg"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/giorey01/webuniversalbackup/internal/jobs"
	"github.com/giorey01/webuniversalbackup/internal/media"
	"github.com/giorey01/webuniversalbackup/internal/service"
	"github.com/giorey01/webuniversalbackup/internal/store"
)

func newPreviewEnv(t *testing.T) (*env, string) {
	t.Helper()
	data := t.TempDir()
	libDir := filepath.Join(data, "library")
	cache := filepath.Join(data, "thumbs")
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	e := newEnvWith(t, envOptions{extra: func(st *store.Store, jm *jobs.Manager, svc *Services, log *slog.Logger) {
		uploads := service.NewUploads(st, jm, service.UploadsConfig{
			StagingDir: filepath.Join(data, "staging"), MaxFileSize: 1 << 20, TTL: 1 << 40,
		}, log)
		lib := service.NewLibrary(st, libDir, log)
		previews := service.NewPreviews(ctx, lib, media.Tools{}, cache, log)
		lib.SetWatcher(previews)
		svc.Uploads, svc.Library, svc.Previews = uploads, lib, previews
		svc.Devices = service.NewDevices(st, st, nil, nil, libDir, log, jm)
		jm.RegisterInternal(service.UploadBackupKind, service.UploadBackupJob{Uploads: uploads, Library: lib})
		jm.RegisterInternal(service.DeviceEraseKind, service.DeviceEraseJob{Devices: st, Library: lib})
	}})
	return e, cache
}

func tinyJPEG(t *testing.T, w, h int) string {
	t.Helper()
	var b bytes.Buffer
	if err := jpeg.Encode(&b, image.NewRGBA(image.Rect(0, 0, w, h)), nil); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func (e *env) get(path, token string, headers ...string) (int, http.Header, []byte) {
	e.t.Helper()
	req, _ := http.NewRequest("GET", e.srv.URL+path, nil)
	req.Header.Set("Authorization", "Bearer "+token)
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer res.Body.Close()
	var buf bytes.Buffer
	_, _ = buf.ReadFrom(res.Body)
	return res.StatusCode, res.Header, buf.Bytes()
}

func TestPreviews(t *testing.T) {
	e, cache := newPreviewEnv(t)
	e.addUser("g@example.com", "giulia password 1", false)
	e.addUser("x@example.com", "other password 1", false)
	g := e.login("g@example.com", "giulia password 1")
	x := e.login("x@example.com", "other password 1")
	photo := tinyJPEG(t, 800, 400)
	e.sendPlain(g, "Pixel", map[string]string{
		"Foto/a.jpg":     photo,
		"Foto/fake.jpg":  "<html><script>alert(1)</script></html>",
		"Download/x.svg": `<svg xmlns="http://www.w3.org/2000/svg" onload="alert(1)"/>`,
		"note.txt":       "prima versione",
	}, false)
	q := func(op, p string, extra ...string) string {
		return "/v1/library/Pixel/" + op + "?path=" + url.QueryEscape(p) + strings.Join(extra, "")
	}

	// Thumbnail: a small JPEG, fit in 360 px, behind the sandbox.
	st, h, body := e.get(q("thumb", "/Foto/a.jpg"), g)
	if st != 200 || h.Get("Content-Type") != "image/jpeg" || !strings.Contains(h.Get("Content-Security-Policy"), "sandbox") {
		t.Fatalf("thumb: %d %v", st, h)
	}
	if cfg, err := jpeg.DecodeConfig(bytes.NewReader(body)); err != nil || cfg.Width != 360 || cfg.Height != 180 {
		t.Fatalf("thumb size: %+v %v", cfg, err)
	}
	if h.Get("Cache-Control") != "no-store" {
		t.Fatalf("cacheable without v: %q", h.Get("Cache-Control"))
	}
	if _, h, _ := e.get(q("thumb", "/Foto/a.jpg", "&v=1"), g); !strings.Contains(h.Get("Cache-Control"), "private") {
		t.Fatalf("not cacheable with v: %q", h.Get("Cache-Control"))
	}
	for i := 0; i < 2; i++ { // the second time from the cache of failures
		if st, _, _ := e.get(q("thumb", "/note.txt"), g); st != 404 {
			t.Fatalf("thumb of text: %d", st)
		}
	}

	// View: by content, never by name.
	if st, h, b := e.get(q("view", "/Foto/a.jpg"), g); st != 200 || h.Get("Content-Type") != "image/jpeg" ||
		!strings.HasPrefix(h.Get("Content-Disposition"), "inline") || string(b) != photo {
		t.Fatalf("view photo: %d %v", st, h)
	}
	for _, p := range []string{"/Foto/fake.jpg", "/Download/x.svg"} {
		r := e.do("GET", q("view", p), g, nil)
		if r.status != 400 || r.body["error"].(map[string]any)["code"] != "not_viewable" {
			t.Fatalf("view %s: %d %v", p, r.status, r.body)
		}
		// Still downloadable, as an attachment.
		if st, h, _ := e.get(q("view", p, "&download=1"), g); st != 200 || h.Get("Content-Type") != "application/octet-stream" ||
			!strings.HasPrefix(h.Get("Content-Disposition"), "attachment") {
			t.Fatalf("download %s: %d %v", p, st, h)
		}
	}
	st, h, b := e.get(q("view", "/note.txt"), g, "Range", "bytes=0-4")
	if st != 206 || string(b) != "prima" || h.Get("Content-Type") != "text/plain; charset=utf-8" {
		t.Fatalf("range: %d %q %v", st, b, h)
	}

	// A changed file keeps its earlier version, which can be seen and downloaded.
	time.Sleep(10 * time.Millisecond)
	e.sendPlain(g, "Pixel", map[string]string{"note.txt": "seconda versione, più lunga"}, false)
	info := e.do("GET", q("info", "/note.txt"), g, nil)
	vs := info.body["versions"].([]any)
	if info.status != 200 || len(vs) != 1 || info.body["sha256"] == "" || info.body["media"].(map[string]any)["kind"] != "text" {
		t.Fatalf("info: %d %v", info.status, info.body)
	}
	ver := vs[0].(map[string]any)["version"].(string)
	if _, _, b := e.get(q("view", "/note.txt", "&version="+url.QueryEscape(ver)), g); string(b) != "prima versione" {
		t.Fatalf("old version: %q", b)
	}
	if r := e.do("GET", q("view", "/note.txt", "&version="+url.QueryEscape(".wub/MANIFEST.sha256")), g, nil); r.status != 404 {
		t.Fatalf("not a version: %d %v", r.status, r.body)
	}
	pinfo := e.do("GET", q("info", "/Foto/a.jpg"), g, nil).body["media"].(map[string]any)
	if pinfo["kind"] != "image" || pinfo["width"].(float64) != 800 || pinfo["thumbnail"] != true {
		t.Fatalf("photo info: %v", pinfo)
	}

	// Other users, the server's folder and paths outside: nothing.
	if r := e.do("GET", q("view", "/Foto/a.jpg"), x, nil); r.status != 404 {
		t.Fatalf("other user: %d", r.status)
	}
	for _, p := range []string{"/.wub/MANIFEST.sha256", "/../../etc/passwd", "/Foto"} {
		if r := e.do("GET", q("view", p), g, nil); r.status != 404 && r.status != 400 {
			t.Fatalf("%s: %d %v", p, r.status, r.body)
		}
	}

	// New photos get their thumbnail in the background; erasing the device drops them.
	userDirs, _ := os.ReadDir(cache)
	if len(userDirs) != 1 {
		t.Fatalf("cache: %v", userDirs)
	}
	dev := e.do("GET", "/v1/devices", g, nil).body["devices"].([]any)[0].(map[string]any)
	job := e.do("POST", "/v1/devices/"+dev["id"].(string)+"/erase", g, map[string]any{"plain": true})
	e.waitStatus(g, job.body["id"].(string), "succeeded")
	left, _ := filepath.Glob(filepath.Join(cache, userDirs[0].Name(), "*"))
	if len(left) != 0 {
		t.Fatalf("thumbnails left after erase: %v", left)
	}
}

// withExifDate puts a DateTime (2020-05-06 07:08:09) in a JPEG.
func withExifDate(jpg string) string {
	tiff := []byte("II*\x00\x08\x00\x00\x00" + // header, IFD0 at 8
		"\x01\x00" + // one entry
		"\x32\x01\x02\x00\x14\x00\x00\x00\x1a\x00\x00\x00" + // DateTime, ASCII, 20 bytes at 26
		"\x00\x00\x00\x00" + // no next IFD
		"2020:05:06 07:08:09\x00")
	seg := append([]byte("Exif\x00\x00"), tiff...)
	n := len(seg) + 2
	app1 := append([]byte{0xFF, 0xE1, byte(n >> 8), byte(n)}, seg...)
	return jpg[:2] + string(app1) + jpg[2:]
}

func TestGallery(t *testing.T) {
	e, _ := newPreviewEnv(t)
	e.addUser("g@example.com", "giulia password 1", false)
	e.addUser("x@example.com", "other password 1", false)
	g := e.login("g@example.com", "giulia password 1")
	x := e.login("x@example.com", "other password 1")
	photo := tinyJPEG(t, 40, 20)
	e.sendPlain(g, "Pixel", map[string]string{"Foto/old.jpg": withExifDate(photo), "Foto/new.jpg": photo, "note.txt": "no"}, false)
	e.sendPlain(g, "iCloud", map[string]string{"IMG-20210203-WA0001.jpg": photo}, false)

	type page struct {
		Items []struct {
			Device, Path string
			Date         time.Time
			DateSource   string `json:"date_source"`
		}
		Total  int
		Months []struct {
			Month         string
			Count, Offset int
		}
		Reading int
	}
	read := func(path, token string) (int, page) {
		st, _, b := e.get(path, token)
		var p page
		_ = json.Unmarshal(b, &p)
		return st, p
	}
	var p page
	for i := 0; ; i++ { // dates are read in the background
		var st int
		if st, p = read("/v1/gallery", g); st != 200 {
			t.Fatalf("gallery: %d", st)
		}
		if p.Reading == 0 && p.Items[len(p.Items)-1].DateSource == "metadata" {
			break
		}
		if i == 100 {
			t.Fatalf("dates never read: %+v", p)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if p.Total != 3 || len(p.Items) != 3 || p.Items[1].Path != "IMG-20210203-WA0001.jpg" || p.Items[1].DateSource != "name" {
		t.Fatalf("not every photo of both devices, and only photos: %+v", p)
	}
	last := p.Items[2]
	if last.Path != "Foto/old.jpg" || last.Date.Year() != 2020 || p.Items[0].DateSource != "file" {
		t.Fatalf("not ordered by the date taken: %+v", p.Items)
	}
	if m := p.Months[len(p.Months)-1]; m.Month != "2020-05" || m.Count != 1 || m.Offset != 2 || len(p.Months) != 3 {
		t.Fatalf("months: %+v", p.Months)
	}
	if _, p := read("/v1/gallery?device=iCloud&limit=1", g); p.Total != 1 || p.Items[0].Device != "iCloud" {
		t.Fatalf("one device: %+v", p)
	}
	if st, _ := read("/v1/gallery?device=Nope", g); st != 404 {
		t.Fatalf("unknown device: %d", st)
	}
	if _, p := read("/v1/gallery", x); p.Total != 0 {
		t.Fatalf("someone else's photos: %+v", p)
	}
}
