package httpapi

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/giorey01/webuniversalbackup/internal/jobs"
	"github.com/giorey01/webuniversalbackup/internal/rclone"
	"github.com/giorey01/webuniversalbackup/internal/service"
	"github.com/giorey01/webuniversalbackup/internal/store"
	"github.com/giorey01/webuniversalbackup/internal/vault"
)

// oauthRclone walks rclone's questions for an OAuth backend: is the machine
// local (the server answers no), the token, then a question with a default.
type oauthRclone struct {
	mu      sync.Mutex
	created map[string]string
	token   string
}

func (f *oauthRclone) Create(_ context.Context, config, _ string, params map[string]string) (rclone.Step, error) {
	f.mu.Lock()
	f.created = params
	f.mu.Unlock()
	_ = os.WriteFile(config, []byte("[account]\ntype = drive\n"), 0o600)
	return rclone.Step{State: "local", Option: &rclone.Option{Name: "config_is_local", Type: "bool"}}, nil
}

func (f *oauthRclone) Continue(_ context.Context, _ string, state, answer string) (rclone.Step, error) {
	switch state {
	case "local":
		return rclone.Step{State: "token", Option: &rclone.Option{Name: "config_token", Help: "rclone authorize \"drive\""}}, nil
	case "token":
		f.mu.Lock()
		f.token = answer
		f.mu.Unlock()
		return rclone.Step{State: "team", Option: &rclone.Option{Name: "config_change_team_drive", Type: "bool", DefaultStr: "false"}}, nil
	case "team":
		return rclone.Step{}, nil
	}
	return rclone.Step{Error: "unexpected"}, nil
}

func (f *oauthRclone) Copy(context.Context, string, string, rclone.CopyOptions, func(rclone.Stats)) (rclone.CopyResult, error) {
	return rclone.CopyResult{}, nil
}

func TestCloudSignInFromTheBrowser(t *testing.T) {
	var mu sync.Mutex
	challenges := map[string]bool{}
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		sum := sha256.Sum256([]byte(r.PostForm.Get("code_verifier")))
		mu.Lock()
		pkce := challenges[base64.RawURLEncoding.EncodeToString(sum[:])]
		mu.Unlock()
		if r.PostForm.Get("client_id") != "cid" || r.PostForm.Get("client_secret") != "sec" {
			w.WriteHeader(401)
			_, _ = w.Write([]byte(`{"error":"invalid_client"}`))
			return
		}
		if r.PostForm.Get("grant_type") != "authorization_code" || r.PostForm.Get("code") != "good" || !pkce ||
			r.PostForm.Get("redirect_uri") != "https://backup.example.com/v1/cloud/oauth/callback" {
			w.WriteHeader(400)
			_, _ = w.Write([]byte(`{"error":"invalid_grant"}`))
			return
		}
		_, _ = w.Write([]byte(`{"access_token":"a1","refresh_token":"r1","expires_in":3600,"token_type":"bearer"}`))
	}))
	defer provider.Close()

	rc := &oauthRclone{}
	data := t.TempDir()
	v, err := vault.Create(filepath.Join(data, "master.key"))
	if err != nil {
		t.Fatal(err)
	}
	e := newEnvWith(t, envOptions{extra: func(st *store.Store, jm *jobs.Manager, svc *Services, log *slog.Logger) {
		lib := service.NewLibrary(st, filepath.Join(data, "library"), log)
		svc.Clouds = service.NewClouds(service.CloudsDeps{Store: st, Devices: st, Vault: v, Rclone: rc, Jobs: jm,
			Library: lib, TmpDir: filepath.Join(data, "rclone"), Log: log, Settings: st, PublicURL: "https://backup.example.com",
			Providers:      []service.CloudProvider{{ID: "google_drive", Label: "Google Drive", Backend: "drive", OAuth: true}},
			OAuthEndpoints: map[string]service.OAuthEndpoint{"google_drive": {AuthURL: "https://accounts.example/auth", TokenURL: provider.URL, Scopes: "drive.readonly"}},
		})
	}})
	e.addUser("admin@example.com", "admin password 1", true)
	e.addUser("g@example.com", "giulia password 1", false)
	admin := e.login("admin@example.com", "admin password 1")
	g := e.login("g@example.com", "giulia password 1")

	// Without an app, the token is pasted as before.
	r := e.do("POST", "/v1/cloud/accounts", g, map[string]any{"name": "Drive 0", "provider": "google_drive"})
	if r.status != 201 || r.body["login_url"] != nil {
		t.Fatalf("no app: %d %v", r.status, r.body)
	}

	// The admin enters the app; nobody else can, and the secret never comes back.
	if r := e.do("PUT", "/v1/settings/cloud-apps/google_drive", g, map[string]any{"client_id": "cid", "client_secret": "sec"}); r.status != 403 {
		t.Fatalf("user set the app: %d", r.status)
	}
	if r := e.do("PUT", "/v1/settings/cloud-apps/google_drive", admin, map[string]any{"client_id": "cid"}); r.status != 400 {
		t.Fatalf("app without secret: %d", r.status)
	}
	if r := e.do("PUT", "/v1/settings/cloud-apps/google_drive", admin, map[string]any{"client_id": "cid", "client_secret": "sec"}); r.status != 200 || r.body["configured"] != true {
		t.Fatalf("set app: %d %v", r.status, r.body)
	}
	r = e.do("GET", "/v1/settings/cloud-apps", admin, nil)
	raw, _ := json.Marshal(r.body)
	if r.body["redirect_uri"] != "https://backup.example.com/v1/cloud/oauth/callback" || strings.Contains(string(raw), "sec\"") {
		t.Fatalf("apps: %s", raw)
	}
	if over := e.do("GET", "/v1/cloud", g, nil); !strings.Contains(mustJSON(over.body), `"browser_login":true`) {
		t.Fatalf("overview: %v", over.body)
	}

	wantSecret := "sec"
	start := func(name string) (id, state, nonce string) {
		t.Helper()
		r := e.do("POST", "/v1/cloud/accounts", g, map[string]any{"name": name, "provider": "google_drive"})
		login, _ := r.body["login_url"].(string)
		u, err := url.Parse(login)
		if r.status != 201 || err != nil || !strings.HasPrefix(login, "https://accounts.example/auth?") {
			t.Fatalf("start: %d %v", r.status, r.body)
		}
		q := u.Query()
		if q.Get("client_id") != "cid" || q.Get("code_challenge_method") != "S256" || q.Get("redirect_uri") != "https://backup.example.com/v1/cloud/oauth/callback" {
			t.Fatalf("login url: %s", login)
		}
		mu.Lock()
		challenges[q.Get("code_challenge")] = true
		mu.Unlock()
		for _, c := range (&http.Response{Header: r.header}).Cookies() {
			if c.Name == "wub_oauth" {
				if !c.HttpOnly || c.SameSite != http.SameSiteLaxMode || c.Path != "/v1/cloud/oauth" {
					t.Fatalf("cookie: %+v", c)
				}
				nonce = c.Value
			}
		}
		if nonce == "" {
			t.Fatal("no nonce cookie")
		}
		rc.mu.Lock()
		created := rc.created
		rc.mu.Unlock()
		if created["client_id"] != "cid" || created["client_secret"] != wantSecret {
			t.Fatalf("rclone not given the app: %v", created)
		}
		return r.body["account"].(map[string]any)["id"].(string), q.Get("state"), nonce
	}
	callback := func(query, nonce string) url.Values {
		t.Helper()
		req, _ := http.NewRequest("GET", e.srv.URL+"/v1/cloud/oauth/callback?"+query, nil)
		if nonce != "" {
			req.AddCookie(&http.Cookie{Name: "wub_oauth", Value: nonce})
		}
		noFollow := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		res, err := noFollow.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		loc, _ := url.Parse(res.Header.Get("Location"))
		if res.StatusCode != 303 || loc.Path != "/cloud" {
			t.Fatalf("callback: %d %s", res.StatusCode, res.Header.Get("Location"))
		}
		return loc.Query()
	}
	status := func(id string) string {
		for _, a := range e.do("GET", "/v1/cloud", g, nil).body["accounts"].([]any) {
			if a.(map[string]any)["id"] == id {
				return a.(map[string]any)["status"].(string)
			}
		}
		return ""
	}

	// Another browser (a link sent to someone) cannot finish the sign-in, and
	// the state is then used up.
	id, state, nonce := start("Drive 1")
	if q := callback("state="+state+"&code=good", ""); q.Get("errore") != "oauth_other_browser" || q.Get("collegato") != id {
		t.Fatalf("other browser: %v", q)
	}
	if q := callback("state="+state+"&code=good", nonce); q.Get("errore") != "oauth_expired" {
		t.Fatalf("state reused: %v", q)
	}
	if q := callback("state=made-up&code=good", nonce); q.Get("errore") != "oauth_expired" {
		t.Fatalf("unknown state: %v", q)
	}

	// Access refused at the service.
	_, state, nonce = start("Drive 2")
	if q := callback("state="+state+"&error=access_denied", nonce); q.Get("errore") != "oauth_denied" {
		t.Fatalf("denied: %v", q)
	}

	// Signed in: the code becomes a token for rclone, the rest is answered.
	id, state, nonce = start("Drive 3")
	if q := callback("state="+state+"&code=good", nonce); q.Get("errore") != "" || q.Get("collegato") != id {
		t.Fatalf("sign in: %v", q)
	}
	if s := status(id); s != "ready" {
		t.Fatalf("account %s", s)
	}
	var tok map[string]any
	rc.mu.Lock()
	_ = json.Unmarshal([]byte(rc.token), &tok)
	rc.mu.Unlock()
	if tok["access_token"] != "a1" || tok["refresh_token"] != "r1" || tok["token_type"] != "Bearer" || tok["expiry"] == nil {
		t.Fatalf("token given to rclone: %v", tok)
	}

	// A wrong secret is reported as such.
	_ = e.do("PUT", "/v1/settings/cloud-apps/google_drive", admin, map[string]any{"client_id": "cid", "client_secret": "bad"})
	wantSecret = "bad"
	_, state, nonce = start("Drive 4")
	if q := callback("state="+state+"&code=good", nonce); q.Get("errore") != "oauth_bad_app" {
		t.Fatalf("bad secret: %v", q)
	}

	// Removing the app goes back to pasting the token.
	if r := e.do("PUT", "/v1/settings/cloud-apps/google_drive", admin, map[string]any{"client_id": ""}); r.status != 200 || r.body["configured"] != false {
		t.Fatalf("remove app: %d %v", r.status, r.body)
	}
	if r := e.do("POST", "/v1/cloud/accounts", g, map[string]any{"name": "Drive 9", "provider": "google_drive"}); r.body["login_url"] != nil {
		t.Fatalf("login url without app: %v", r.body)
	}
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
