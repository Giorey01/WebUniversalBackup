package httpapi

import (
	"fmt"
	"testing"
)

func TestLoginLimitIsPerIPNotPerAccount(t *testing.T) {
	e := newEnv(t)
	e.addUser("a@example.com", "a good password", false)
	bad := map[string]string{"email": "a@example.com", "password": "nope nope nope"}
	for i := 0; i < 3; i++ {
		e.do("POST", "/v1/auth/login", "", bad, "X-Forwarded-For", "203.0.113.9")
	}
	if r := e.do("POST", "/v1/auth/login", "", bad, "X-Forwarded-For", "203.0.113.9"); r.status != 429 {
		t.Fatalf("attacker IP not throttled: %d", r.status)
	}
	// The owner, from another address, is not locked out by the attacker.
	good := map[string]string{"email": "a@example.com", "password": "a good password"}
	if r := e.do("POST", "/v1/auth/login", "", good, "X-Forwarded-For", "198.51.100.7"); r.status != 200 {
		t.Fatalf("owner locked out: %d %v", r.status, r.body)
	}
}

func TestAccountLimitAcrossIPs(t *testing.T) {
	e := newEnv(t)
	e.addUser("a@example.com", "a good password", false)
	bad := map[string]string{"email": "a@example.com", "password": "nope nope nope"}
	for i := 0; i < 3*10; i++ { // 10× the per-IP limit of 3
		e.do("POST", "/v1/auth/login", "", bad, "X-Forwarded-For", fmt.Sprintf("203.0.113.%d", i))
	}
	if r := e.do("POST", "/v1/auth/login", "", bad, "X-Forwarded-For", "192.0.2.1"); r.status != 429 {
		t.Fatalf("distributed guessing not throttled: %d", r.status)
	}
}

func TestChangePasswordAndSessions(t *testing.T) {
	e := newEnv(t)
	e.addUser("a@example.com", "a good password", false)
	s1 := e.login("a@example.com", "a good password")
	s2 := e.login("a@example.com", "a good password")

	r := e.do("GET", "/v1/me/sessions", s1, nil)
	if r.status != 200 || len(r.body["sessions"].([]any)) != 2 {
		t.Fatalf("sessions: %d %v", r.status, r.body)
	}
	current := 0
	for _, x := range r.body["sessions"].([]any) {
		if x.(map[string]any)["current"] == true {
			current++
		}
	}
	if current != 1 {
		t.Fatalf("expected exactly one current session: %v", r.body)
	}

	if r := e.do("PUT", "/v1/me/password", s1, map[string]string{"current_password": "wrong password!", "new_password": "a new good password"}); r.status != 403 {
		t.Fatalf("wrong current password: %d", r.status)
	}
	if r := e.do("PUT", "/v1/me/password", s1, map[string]string{"current_password": "a good password", "new_password": "short"}); r.status != 400 {
		t.Fatalf("weak new password: %d", r.status)
	}
	if r := e.do("PUT", "/v1/me/password", s1, map[string]string{"current_password": "a good password", "new_password": "a new good password"}); r.status != 204 {
		t.Fatalf("change password: %d %v", r.status, r.body)
	}
	if r := e.do("GET", "/v1/me", s1, nil); r.status != 200 {
		t.Fatalf("current session ended: %d", r.status)
	}
	if r := e.do("GET", "/v1/me", s2, nil); r.status != 401 {
		t.Fatalf("other session survived: %d", r.status)
	}
	if r := e.do("POST", "/v1/auth/login", "", map[string]string{"email": "a@example.com", "password": "a good password"}); r.status != 401 {
		t.Fatalf("old password still works: %d", r.status)
	}
	s3 := e.login("a@example.com", "a new good password")

	// Ending a session by id.
	var id3 string
	for _, x := range e.do("GET", "/v1/me/sessions", s1, nil).body["sessions"].([]any) {
		if m := x.(map[string]any); m["current"] != true {
			id3 = m["id"].(string)
		}
	}
	if r := e.do("DELETE", "/v1/me/sessions/"+id3, s1, nil); r.status != 204 {
		t.Fatalf("delete session: %d", r.status)
	}
	if r := e.do("GET", "/v1/me", s3, nil); r.status != 401 {
		t.Fatalf("deleted session still works: %d", r.status)
	}
}

func TestAdminManagesUsers(t *testing.T) {
	e := newEnv(t)
	e.addUser("admin@example.com", "admin password 123", true)
	e.addUser("g@example.com", "giulia password 1", false)
	adm := e.login("admin@example.com", "admin password 123")
	g := e.login("g@example.com", "giulia password 1")
	gTok := e.do("POST", "/v1/tokens", g, map[string]any{"name": "agent"}).body["token"].(string)
	gID := e.do("GET", "/v1/me", g, nil).body["id"].(string)
	admID := e.do("GET", "/v1/me", adm, nil).body["id"].(string)

	if r := e.do("PATCH", "/v1/users/"+gID, g, map[string]any{"is_admin": true}); r.status != 403 {
		t.Fatalf("non-admin promotes self: %d", r.status)
	}
	for _, body := range []map[string]any{{"is_admin": false}, {"disabled": true}} {
		if r := e.do("PATCH", "/v1/users/"+admID, adm, body); r.status != 409 {
			t.Fatalf("self lockout %v: %d", body, r.status)
		}
	}
	if r := e.do("DELETE", "/v1/users/"+admID, adm, nil); r.status != 409 {
		t.Fatalf("self delete: %d", r.status)
	}

	// Disable: sessions end, tokens stop working, sign-in refused.
	r := e.do("PATCH", "/v1/users/"+gID, adm, map[string]any{"disabled": true})
	if r.status != 200 || r.body["disabled"] != true {
		t.Fatalf("disable: %d %v", r.status, r.body)
	}
	for _, tok := range []string{g, gTok} {
		if r := e.do("GET", "/v1/me", tok, nil); r.status != 401 {
			t.Fatalf("disabled user's credential works: %d", r.status)
		}
	}
	if r := e.do("POST", "/v1/auth/login", "", map[string]string{"email": "g@example.com", "password": "giulia password 1"}); r.status != 403 {
		t.Fatalf("disabled sign-in: %d", r.status)
	}
	// Re-enable: the API token works again; reset password.
	e.do("PATCH", "/v1/users/"+gID, adm, map[string]any{"disabled": false})
	if r := e.do("GET", "/v1/me", gTok, nil); r.status != 200 {
		t.Fatalf("re-enabled token: %d", r.status)
	}
	if r := e.do("PATCH", "/v1/users/"+gID, adm, map[string]any{"password": "reset password 99"}); r.status != 200 {
		t.Fatalf("reset password: %d", r.status)
	}
	e.login("g@example.com", "reset password 99")

	if r := e.do("DELETE", "/v1/users/"+gID, adm, nil); r.status != 204 {
		t.Fatalf("delete: %d", r.status)
	}
	if r := e.do("GET", "/v1/me", gTok, nil); r.status != 401 {
		t.Fatalf("deleted user's token: %d", r.status)
	}
	if r := e.do("PATCH", "/v1/users/"+gID, adm, map[string]any{"disabled": true}); r.status != 404 {
		t.Fatalf("update deleted user: %d", r.status)
	}
}
