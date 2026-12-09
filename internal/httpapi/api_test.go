package httpapi

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/giorey01/webuniversalbackup/api"
	"github.com/giorey01/webuniversalbackup/internal/auth"
	"github.com/giorey01/webuniversalbackup/internal/config"
	"github.com/giorey01/webuniversalbackup/internal/domain"
	"github.com/giorey01/webuniversalbackup/internal/jobs"
	"github.com/giorey01/webuniversalbackup/internal/service"
	"github.com/giorey01/webuniversalbackup/internal/store"
	"github.com/giorey01/webuniversalbackup/internal/vault"
)

// blockingHandler runs until released or canceled, so tests control job timing.
type blockingHandler struct{ release chan struct{} }

func (h blockingHandler) ValidateParams(p json.RawMessage) error {
	var m map[string]any
	if err := json.Unmarshal(p, &m); err != nil {
		return errors.New("params must be an object")
	}
	if _, bad := m["bad"]; bad {
		return errors.New("bad param")
	}
	return nil
}

func (h blockingHandler) Run(ctx context.Context, run jobs.Run) (jobs.Outcome, error) {
	run.Report(jobs.Progress{Phase: "working", Done: 1, Total: 2})
	select {
	case <-ctx.Done():
		return jobs.Outcome{}, ctx.Err()
	case <-h.release:
		run.Report(jobs.Progress{Phase: "finishing", Done: 2, Total: 2})
		return jobs.Outcome{Result: map[string]any{"ok": true},
			Exclusions: []jobs.Exclusion{{Item: "/private", Reason: "not readable"}}}, nil
	}
}

type env struct {
	t       *testing.T
	srv     *httptest.Server
	store   *store.Store
	release chan struct{}
}

func newEnv(t *testing.T) *env {
	t.Helper()
	return newEnvWith(t, envOptions{})
}

type envOptions struct {
	requireMFA bool
	// extra adds services and job kinds before the workers start.
	extra func(st *store.Store, jm *jobs.Manager, svc *Services, log *slog.Logger)
}

// newEnvWith builds a server over an in-memory database.
func newEnvWith(t *testing.T, opts envOptions) *env {
	t.Helper()
	extra := opts.extra
	ctx, cancel := context.WithCancel(context.Background())
	st, err := store.OpenMemory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	jm := jobs.NewManager(st, log, 1)
	release := make(chan struct{})
	jm.Register("test.block", blockingHandler{release: release})
	v, err := vault.Create(filepath.Join(t.TempDir(), "master.key"))
	if err != nil {
		t.Fatal(err)
	}
	accounts := service.NewAccounts(service.AccountsDeps{Users: st, Creds: st, MFA: st, Sealer: v},
		service.AccountsConfig{SessionTTL: time.Hour, MaxLoginFails: 3}, log)
	svc := Services{Accounts: accounts, Jobs: jm, Health: st}
	if extra != nil {
		extra(st, jm, &svc, log)
	}
	wait, err := jm.Start(ctx)
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse("https://backup.example.com")
	cfg := config.Config{PublicURL: u, TrustProxy: true, RequireMFA: opts.requireMFA}
	ts := httptest.NewServer(New(cfg, svc, log, "test").Handler())
	t.Cleanup(func() {
		ts.Close()
		cancel()
		wait()
		st.Close()
	})
	return &env{t: t, srv: ts, store: st, release: release}
}

func (e *env) addUser(email, pw string, admin bool) {
	h, err := auth.HashPassword(pw)
	if err != nil {
		e.t.Fatal(err)
	}
	if _, err := e.store.CreateUser(context.Background(), email, h, admin); err != nil {
		e.t.Fatal(err)
	}
}

type resp struct {
	status int
	header http.Header
	body   map[string]any
}

func (e *env) do(method, path, token string, body any, headers ...string) resp {
	e.t.Helper()
	var r io.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		r = strings.NewReader(string(raw))
	}
	req, _ := http.NewRequest(method, e.srv.URL+path, r)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer res.Body.Close()
	out := resp{status: res.StatusCode, header: res.Header}
	raw, _ := io.ReadAll(res.Body)
	if len(raw) > 0 && strings.HasPrefix(res.Header.Get("Content-Type"), "application/json") {
		if err := json.Unmarshal(raw, &out.body); err != nil {
			e.t.Fatalf("bad JSON from %s %s: %s", method, path, raw)
		}
	}
	return out
}

func (e *env) login(email, pw string) string {
	e.t.Helper()
	r := e.do("POST", "/v1/auth/login", "", map[string]string{"email": email, "password": pw})
	if r.status != 200 {
		e.t.Fatalf("login: %d %v", r.status, r.body)
	}
	return r.body["token"].(string)
}

func (e *env) waitStatus(token, id string, want string) map[string]any {
	e.t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		r := e.do("GET", "/v1/jobs/"+id, token, nil)
		if r.body["status"] == want {
			return r.body
		}
		time.Sleep(20 * time.Millisecond)
	}
	e.t.Fatalf("job %s never reached %s", id, want)
	return nil
}

func TestRoutesMatchContract(t *testing.T) {
	var doc struct {
		Paths map[string]map[string]any `yaml:"paths"`
	}
	if err := yaml.Unmarshal(api.OpenAPI, &doc); err != nil {
		t.Fatal(err)
	}
	var inSpec []string
	for path, ops := range doc.Paths {
		for method := range ops {
			switch method {
			case "get", "post", "put", "patch", "delete":
				inSpec = append(inSpec, strings.ToUpper(method)+" "+path)
			}
		}
	}
	var inCode []string
	for _, r := range New(config.Config{}, Services{}, nil, "").Routes() {
		inCode = append(inCode, r.Method+" "+r.Path)
	}
	sort.Strings(inSpec)
	sort.Strings(inCode)
	if strings.Join(inSpec, "\n") != strings.Join(inCode, "\n") {
		t.Fatalf("routes differ from api/openapi.yaml\nspec:\n%s\n\ncode:\n%s",
			strings.Join(inSpec, "\n"), strings.Join(inCode, "\n"))
	}
}

func TestAuthFlow(t *testing.T) {
	e := newEnv(t)
	e.addUser("admin@example.com", "admin password 123", true)

	if r := e.do("GET", "/v1/me", "", nil); r.status != 401 {
		t.Fatalf("anonymous /v1/me: %d", r.status)
	}
	if r := e.do("POST", "/v1/auth/login", "", map[string]string{"email": "admin@example.com", "password": "wrong password!!"}); r.status != 401 {
		t.Fatalf("wrong password: %d", r.status)
	}
	tok := e.login("ADMIN@example.com", "admin password 123")
	if r := e.do("GET", "/v1/me", tok, nil); r.status != 200 || r.body["email"] != "admin@example.com" {
		t.Fatalf("me: %d %v", r.status, r.body)
	}

	// Admin creates a user; the user cannot list users.
	r := e.do("POST", "/v1/users", tok, map[string]any{"email": "giulia@example.com", "password": "giulia password 1"})
	if r.status != 201 {
		t.Fatalf("create user: %d %v", r.status, r.body)
	}
	if r := e.do("POST", "/v1/users", tok, map[string]any{"email": "giulia@example.com", "password": "giulia password 1"}); r.status != 409 {
		t.Fatalf("duplicate user: %d", r.status)
	}
	if r := e.do("POST", "/v1/users", tok, map[string]any{"email": "x@example.com", "password": "short"}); r.status != 400 {
		t.Fatalf("weak password: %d", r.status)
	}
	userTok := e.login("giulia@example.com", "giulia password 1")
	if r := e.do("GET", "/v1/users", userTok, nil); r.status != 403 {
		t.Fatalf("non-admin list users: %d", r.status)
	}

	// API tokens: secret shown once, usable, revocable.
	r = e.do("POST", "/v1/tokens", userTok, map[string]any{"name": "laptop agent"})
	if r.status != 201 || !strings.HasPrefix(r.body["token"].(string), "wubt_") {
		t.Fatalf("create token: %d %v", r.status, r.body)
	}
	apiTok, apiID := r.body["token"].(string), r.body["id"].(string)
	if r := e.do("GET", "/v1/tokens", apiTok, nil); r.status != 200 || len(r.body["tokens"].([]any)) != 1 {
		t.Fatalf("list tokens: %d %v", r.status, r.body)
	} else if _, leaked := r.body["tokens"].([]any)[0].(map[string]any)["token"]; leaked {
		t.Fatal("token list leaks secrets")
	}
	if r := e.do("DELETE", "/v1/tokens/"+apiID, tok, nil); r.status != 404 {
		t.Fatalf("other user's token delete: %d", r.status)
	}
	if r := e.do("DELETE", "/v1/tokens/"+apiID, userTok, nil); r.status != 204 {
		t.Fatalf("delete token: %d", r.status)
	}
	if r := e.do("GET", "/v1/me", apiTok, nil); r.status != 401 {
		t.Fatalf("revoked token still works: %d", r.status)
	}

	// Logout ends the session.
	if r := e.do("POST", "/v1/auth/logout", userTok, nil); r.status != 204 {
		t.Fatalf("logout: %d", r.status)
	}
	if r := e.do("GET", "/v1/me", userTok, nil); r.status != 401 {
		t.Fatalf("session after logout: %d", r.status)
	}
}

func TestLoginRateLimit(t *testing.T) {
	e := newEnv(t)
	e.addUser("a@example.com", "a good password", false)
	for i := 0; i < 3; i++ {
		e.do("POST", "/v1/auth/login", "", map[string]string{"email": "a@example.com", "password": "nope nope nope"})
	}
	r := e.do("POST", "/v1/auth/login", "", map[string]string{"email": "a@example.com", "password": "a good password"})
	if r.status != 429 || r.header.Get("Retry-After") == "" {
		t.Fatalf("expected 429 with Retry-After, got %d", r.status)
	}
}

func TestCookieRequiresOrigin(t *testing.T) {
	e := newEnv(t)
	e.addUser("a@example.com", "a good password", false)
	tok := e.login("a@example.com", "a good password")
	post := func(origin string) int {
		req, _ := http.NewRequest("POST", e.srv.URL+"/v1/jobs", strings.NewReader(`{"kind":"test.block"}`))
		req.AddCookie(&http.Cookie{Name: sessionCookie, Value: tok})
		req.Header.Set("Content-Type", "application/json")
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res.StatusCode
	}
	if s := post("https://evil.example"); s != 403 {
		t.Fatalf("foreign origin: %d", s)
	}
	if s := post(""); s != 403 {
		t.Fatalf("missing origin: %d", s)
	}
	if s := post("https://backup.example.com"); s != 202 {
		t.Fatalf("own origin: %d", s)
	}
}

func TestJobLifecycle(t *testing.T) {
	e := newEnv(t)
	e.addUser("a@example.com", "a good password", false)
	e.addUser("b@example.com", "b good password", false)
	a := e.login("a@example.com", "a good password")
	b := e.login("b@example.com", "b good password")

	if r := e.do("POST", "/v1/jobs", a, map[string]any{"kind": "nope"}); r.status != 400 || r.body["error"].(map[string]any)["code"] != "unknown_kind" {
		t.Fatalf("unknown kind: %d %v", r.status, r.body)
	}
	if r := e.do("POST", "/v1/jobs", a, map[string]any{"kind": "test.block", "params": map[string]any{"bad": 1}}); r.status != 400 {
		t.Fatalf("invalid params: %d", r.status)
	}

	r := e.do("POST", "/v1/jobs", a, map[string]any{"kind": "test.block"}, "Idempotency-Key", "k1")
	if r.status != 202 || r.header.Get("Location") == "" {
		t.Fatalf("create: %d %v", r.status, r.body)
	}
	id := r.body["id"].(string)
	if r := e.do("POST", "/v1/jobs", a, map[string]any{"kind": "test.block"}, "Idempotency-Key", "k1"); r.status != 200 || r.body["id"] != id {
		t.Fatalf("idempotent repeat: %d %v", r.status, r.body)
	}

	// Another user cannot see, follow or cancel it.
	for _, p := range []string{"/v1/jobs/" + id, "/v1/jobs/" + id + "/events"} {
		if r := e.do("GET", p, b, nil); r.status != 404 {
			t.Fatalf("%s as other user: %d", p, r.status)
		}
	}
	if r := e.do("POST", "/v1/jobs/"+id+"/cancel", b, nil); r.status != 404 {
		t.Fatalf("cancel as other user: %d", r.status)
	}
	if r := e.do("GET", "/v1/jobs", b, nil); len(r.body["jobs"].([]any)) != 0 {
		t.Fatalf("other user sees jobs: %v", r.body)
	}

	e.waitStatus(a, id, domain.JobRunning)

	// Follow with SSE while the job finishes.
	req, _ := http.NewRequest("GET", e.srv.URL+"/v1/jobs/"+id+"/events", nil)
	req.Header.Set("Authorization", "Bearer "+a)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if ct := res.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("content type %q", ct)
	}
	close(e.release)
	var last map[string]any
	sc := bufio.NewScanner(res.Body)
	for sc.Scan() {
		if data, ok := strings.CutPrefix(sc.Text(), "data: "); ok {
			last = nil
			if err := json.Unmarshal([]byte(data), &last); err != nil {
				t.Fatal(err)
			}
		}
	}
	if last == nil || last["status"] != domain.JobSucceededWithExclusions {
		t.Fatalf("last event: %v", last)
	}
	if p := last["progress"].(map[string]any); p["phase"] != "finishing" {
		t.Fatalf("final progress not saved: %v", p)
	}
	excl := last["result"].(map[string]any)["exclusions"].([]any)
	if len(excl) != 1 || excl[0].(map[string]any)["item"] != "/private" {
		t.Fatalf("exclusions: %v", excl)
	}

	// Pagination.
	e.do("POST", "/v1/jobs", a, map[string]any{"kind": "test.block"})
	r = e.do("GET", "/v1/jobs?limit=1", a, nil)
	if len(r.body["jobs"].([]any)) != 1 || r.body["next_before"] == nil {
		t.Fatalf("page 1: %v", r.body)
	}
	r = e.do("GET", "/v1/jobs?limit=1&before="+r.body["next_before"].(string), a, nil)
	if len(r.body["jobs"].([]any)) != 1 || r.body["jobs"].([]any)[0].(map[string]any)["id"] != id || r.body["next_before"] != nil {
		t.Fatalf("page 2: %v", r.body)
	}
}

func TestCancelRunningJob(t *testing.T) {
	e := newEnv(t)
	e.addUser("a@example.com", "a good password", false)
	a := e.login("a@example.com", "a good password")
	id := e.do("POST", "/v1/jobs", a, map[string]any{"kind": "test.block"}).body["id"].(string)
	e.waitStatus(a, id, domain.JobRunning)
	r := e.do("POST", "/v1/jobs/"+id+"/cancel", a, nil)
	if r.status != 200 {
		t.Fatalf("cancel: %d", r.status)
	}
	j := e.waitStatus(a, id, domain.JobCanceled)
	if j["finished_at"] == nil {
		t.Fatal("canceled job has no finished_at")
	}
	// Canceling again changes nothing.
	if r := e.do("POST", "/v1/jobs/"+id+"/cancel", a, nil); r.body["status"] != domain.JobCanceled {
		t.Fatalf("second cancel: %v", r.body)
	}
}

func TestBadRequests(t *testing.T) {
	e := newEnv(t)
	e.addUser("a@example.com", "a good password", false)
	a := e.login("a@example.com", "a good password")
	cases := []struct {
		body string
		want int
	}{
		{"", 400},
		{"{", 400},
		{`{"kind":"test.block","extra":1}`, 400},
		{`{"kind":"test.block"} {}`, 400},
		{`{"kind":"test.block","params":` + strings.Repeat(" ", 2<<20) + `{}}`, 413},
	}
	for _, c := range cases {
		req, _ := http.NewRequest("POST", e.srv.URL+"/v1/jobs", strings.NewReader(c.body))
		req.Header.Set("Authorization", "Bearer "+a)
		req.Header.Set("Content-Type", "application/json")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != c.want {
			t.Errorf("body %.40q: got %d want %d", c.body, res.StatusCode, c.want)
		}
	}
	if r := e.do("GET", "/nope", "", nil); r.status != 404 {
		t.Fatalf("unknown path: %d", r.status)
	}
	if r := e.do("GET", "/v1/me", "", nil, "Authorization", "Basic abc"); r.status != 401 {
		t.Fatalf("basic auth: %d", r.status)
	}
}

func TestRequestDecodingAndMethods(t *testing.T) {
	e := newEnv(t)
	e.addUser("a@example.com", "admin password 1", true)
	tok := e.login("a@example.com", "admin password 1")
	send := func(method, path, ct, body string) (int, http.Header, string) {
		req, _ := http.NewRequest(method, e.srv.URL+path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+tok)
		if ct != "" {
			req.Header.Set("Content-Type", ct)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return res.StatusCode, res.Header, string(b)
	}
	for _, c := range []struct {
		name, ct, body string
		want           int
	}{
		{"charset is fine", "application/json; charset=utf-8", `{"kind":"test.block"}`, 202},
		{"null", "application/json", `null`, 400},
		{"array", "application/json", `[]`, 400},
		{"two objects", "application/json", `{"kind":"test.block"} {"kind":"x"}`, 400},
		{"unknown field", "application/json", `{"kind":"test.block","nope":1}`, 400},
		{"lookalike type", "application/jsonp", `{"kind":"test.block"}`, 415},
		{"truncated", "application/json", `{"kind":`, 400},
	} {
		st, _, body := send("POST", "/v1/jobs", c.ct, c.body)
		if st != c.want {
			t.Errorf("%s: %d %s", c.name, st, body)
		}
		if st == 202 {
			var j map[string]any
			json.Unmarshal([]byte(body), &j)
			e.do("POST", "/v1/jobs/"+j["id"].(string)+"/cancel", tok, nil)
		}
	}
	st, h, _ := send("DELETE", "/v1/jobs", "", "")
	if st != 405 || !strings.Contains(h.Get("Allow"), "GET") || !strings.Contains(h.Get("Allow"), "POST") {
		t.Fatalf("405: %d %v", st, h.Get("Allow"))
	}
	if st, _, _ := send("GET", "/v1/nothing-here", "", ""); st != 404 {
		t.Fatalf("unknown path: %d", st)
	}
}

func TestRouteWithoutAccessLevelIsRefused(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("a route with the zero access level was accepted")
		}
	}()
	mustHaveAccess(Route{Method: "GET", Path: "/v1/x"})
}

func TestEveryRouteHasAccessLevel(t *testing.T) {
	for _, r := range New(config.Config{}, Services{}, nil, "").Routes() {
		mustHaveAccess(r) // panics, failing the test, on a missing level
	}
}

// TestForbiddenDocumented checks that every operation for which requireAuth can
// answer 403 (mfa_enrollment_required, forbidden, bad_origin) declares it.
func TestForbiddenDocumented(t *testing.T) {
	var doc struct {
		Paths map[string]map[string]struct {
			Responses map[string]map[string]any `yaml:"responses"`
		} `yaml:"paths"`
	}
	if err := yaml.Unmarshal(api.OpenAPI, &doc); err != nil {
		t.Fatal(err)
	}
	var missing []string
	for _, r := range New(config.Config{}, Services{}, nil, "").Routes() {
		canForbid := r.Auth == signedIn || r.Auth == adminOnly || (r.Auth == enrolling && !isSafeMethod(r.Method))
		if !canForbid {
			continue
		}
		res := doc.Paths[r.Path][strings.ToLower(r.Method)].Responses["403"]
		if res["$ref"] != "#/components/responses/Forbidden" {
			missing = append(missing, r.Method+" "+r.Path)
		}
	}
	sort.Strings(missing)
	if len(missing) > 0 {
		t.Fatalf("operations that can answer 403 without declaring the Forbidden response:\n%s", strings.Join(missing, "\n"))
	}
}
