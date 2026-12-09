package httpapi

import (
	"encoding/base32"
	"strings"
	"testing"
	"time"

	"github.com/giorey01/webuniversalbackup/internal/auth"
)

func codeFor(t *testing.T, secret string, offsetSteps int) string {
	t.Helper()
	raw, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(secret)
	if err != nil {
		t.Fatal(err)
	}
	return auth.TOTPCode(raw, uint64(time.Now().Unix()/30+int64(offsetSteps)))
}

// enableTOTP turns 2FA on for the session's user and returns the secret and recovery codes.
func (e *env) enableTOTP(tok, password string) (string, []string) {
	e.t.Helper()
	r := e.do("POST", "/v1/me/totp", tok, map[string]string{"password": password})
	if r.status != 200 || !strings.HasPrefix(r.body["otpauth_url"].(string), "otpauth://totp/") {
		e.t.Fatalf("begin: %d %v", r.status, r.body)
	}
	secret := r.body["secret"].(string)
	if r := e.do("POST", "/v1/me/totp/confirm", tok, map[string]string{"code": "000000"}); r.status != 400 {
		e.t.Fatalf("wrong first code: %d", r.status)
	}
	r = e.do("POST", "/v1/me/totp/confirm", tok, map[string]string{"code": codeFor(e.t, secret, -1)})
	if r.status != 200 {
		e.t.Fatalf("confirm: %d %v", r.status, r.body)
	}
	var codes []string
	for _, c := range r.body["recovery_codes"].([]any) {
		codes = append(codes, c.(string))
	}
	return secret, codes
}

func TestTOTPSignIn(t *testing.T) {
	e := newEnv(t)
	e.addUser("g@example.com", "giulia password 1", false)
	tok := e.login("g@example.com", "giulia password 1")
	if r := e.do("POST", "/v1/me/totp", tok, map[string]string{"password": "wrong password!"}); r.status != 403 {
		t.Fatalf("begin with wrong password: %d", r.status)
	}
	secret, codes := e.enableTOTP(tok, "giulia password 1")
	if len(codes) != 10 {
		t.Fatalf("recovery codes: %v", codes)
	}
	if r := e.do("GET", "/v1/me", tok, nil); r.body["totp_enabled"] != true {
		t.Fatalf("me: %v", r.body)
	}
	if r := e.do("POST", "/v1/me/totp", tok, map[string]string{"password": "giulia password 1"}); r.status != 409 {
		t.Fatalf("begin while enabled: %d", r.status)
	}

	login := func(extra map[string]string) resp {
		body := map[string]string{"email": "g@example.com", "password": "giulia password 1"}
		for k, v := range extra {
			body[k] = v
		}
		return e.do("POST", "/v1/auth/login", "", body)
	}
	errCode := func(r resp) string { return r.body["error"].(map[string]any)["code"].(string) }

	if r := login(nil); r.status != 401 || errCode(r) != "mfa_required" {
		t.Fatalf("without code: %d %v", r.status, r.body)
	}
	if r := login(map[string]string{"totp_code": "123456"}); r.status != 401 || errCode(r) != "invalid_mfa_code" {
		t.Fatalf("wrong code: %d %v", r.status, r.body)
	}
	code := codeFor(t, secret, 0)
	if r := login(map[string]string{"totp_code": code}); r.status != 200 {
		t.Fatalf("right code: %d %v", r.status, r.body)
	}
	if r := login(map[string]string{"totp_code": code}); r.status != 401 {
		t.Fatalf("replayed code: %d", r.status)
	}
	// Recovery codes: case and dashes do not matter; each works once.
	rc := strings.ToUpper(strings.ReplaceAll(codes[0], "-", ""))
	if r := e.do("POST", "/v1/auth/login", "", map[string]string{"email": "g@example.com", "password": "giulia password 1", "recovery_code": rc}, "X-Forwarded-For", "198.51.100.1"); r.status != 200 {
		t.Fatalf("recovery code: %d %v", r.status, r.body)
	}
	if r := e.do("POST", "/v1/auth/login", "", map[string]string{"email": "g@example.com", "password": "giulia password 1", "recovery_code": rc}, "X-Forwarded-For", "198.51.100.1"); r.status != 401 {
		t.Fatalf("recovery code reused: %d", r.status)
	}
	if r := e.do("GET", "/v1/me/totp", tok, nil); r.body["recovery_codes_left"] != float64(9) {
		t.Fatalf("status: %v", r.body)
	}

	// Turning it off needs the password and a code.
	if r := e.do("DELETE", "/v1/me/totp", tok, map[string]string{"password": "giulia password 1", "totp_code": "000000"}, "X-Forwarded-For", "198.51.100.9"); r.status != 403 {
		t.Fatalf("disable with wrong code: %d", r.status)
	}
	if r := e.do("DELETE", "/v1/me/totp", tok, map[string]string{"password": "giulia password 1", "recovery_code": codes[1]}, "X-Forwarded-For", "198.51.100.2"); r.status != 204 {
		t.Fatalf("disable: %d %v", r.status, r.body)
	}
	if r := e.do("POST", "/v1/auth/login", "", map[string]string{"email": "g@example.com", "password": "giulia password 1"}, "X-Forwarded-For", "198.51.100.3"); r.status != 200 {
		t.Fatalf("login after disable: %d", r.status)
	}
}

func TestAdminResetsTOTP(t *testing.T) {
	e := newEnv(t)
	e.addUser("admin@example.com", "admin password 123", true)
	e.addUser("g@example.com", "giulia password 1", false)
	adm := e.login("admin@example.com", "admin password 123")
	g := e.login("g@example.com", "giulia password 1")
	e.enableTOTP(g, "giulia password 1")
	id := e.do("GET", "/v1/me", g, nil).body["id"].(string)
	if r := e.do("PATCH", "/v1/users/"+id, adm, map[string]any{"reset_totp": true}); r.status != 200 || r.body["totp_enabled"] != false {
		t.Fatalf("reset: %d %v", r.status, r.body)
	}
	e.login("g@example.com", "giulia password 1")
}

func TestRequireMFA(t *testing.T) {
	e := newEnvWith(t, envOptions{requireMFA: true})
	e.addUser("g@example.com", "giulia password 1", false)
	tok := e.login("g@example.com", "giulia password 1")
	if r := e.do("GET", "/v1/jobs", tok, nil); r.status != 403 || r.body["error"].(map[string]any)["code"] != "mfa_enrollment_required" {
		t.Fatalf("blocked route: %d %v", r.status, r.body)
	}
	if r := e.do("GET", "/v1/me", tok, nil); r.status != 200 {
		t.Fatalf("/v1/me must stay open: %d", r.status)
	}
	e.enableTOTP(tok, "giulia password 1")
	if r := e.do("GET", "/v1/jobs", tok, nil); r.status != 200 {
		t.Fatalf("after enrolling: %d %v", r.status, r.body)
	}
}
