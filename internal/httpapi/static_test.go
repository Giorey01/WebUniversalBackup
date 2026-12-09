package httpapi

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/giorey01/webuniversalbackup/internal/config"
)

func TestWebAppServing(t *testing.T) {
	files := fstest.MapFS{
		"index.html":       {Data: []byte("<html>app</html>")},
		"assets/app-1a.js": {Data: []byte("console.log(1)")},
	}
	u, _ := url.Parse("https://backup.example.com")
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	ts := httptest.NewServer(New(config.Config{PublicURL: u}, Services{Web: files}, log, "").Handler())
	defer ts.Close()

	get := func(method, path string) (*http.Response, string) {
		req, _ := http.NewRequest(method, ts.URL+path, nil)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return res, string(b)
	}

	for _, p := range []string{"/", "/backup/abc", "/carica?x=1"} {
		res, body := get("GET", p)
		if res.StatusCode != 200 || body != "<html>app</html>" || !strings.Contains(res.Header.Get("Content-Security-Policy"), "script-src 'self'") {
			t.Fatalf("%s: %d %q %v", p, res.StatusCode, body, res.Header)
		}
		if res.Header.Get("Cache-Control") != "no-cache" {
			t.Fatalf("%s cache: %s", p, res.Header.Get("Cache-Control"))
		}
	}
	res, body := get("GET", "/assets/app-1a.js")
	if res.StatusCode != 200 || body != "console.log(1)" || !strings.Contains(res.Header.Get("Cache-Control"), "immutable") ||
		!strings.HasPrefix(res.Header.Get("Content-Type"), "text/javascript") {
		t.Fatalf("asset: %d %q %v", res.StatusCode, body, res.Header)
	}
	if res, _ := get("GET", "/assets/missing.js"); res.StatusCode != 404 {
		t.Fatalf("missing asset must not fall back to index.html: %d", res.StatusCode)
	}
	if res, body := get("GET", "/v1/nope"); res.StatusCode != 404 || !strings.Contains(body, "not_found") {
		t.Fatalf("unknown API path: %d %s", res.StatusCode, body)
	}
	if res, _ := get("POST", "/backup"); res.StatusCode != 404 {
		t.Fatalf("POST to a page: %d", res.StatusCode)
	}
	if res, _ := get("GET", "/../../etc/passwd"); res.StatusCode != 200 {
		t.Fatalf("traversal should land on index.html: %d", res.StatusCode)
	}
}
