package auth

import (
	"strings"
	"testing"
	"time"
)

func TestHashAndVerify(t *testing.T) {
	h, err := HashPassword("correct horse battery staple")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(h, "$argon2id$v=19$") {
		t.Fatalf("unexpected format %q", h)
	}
	if ok, err := VerifyPassword("correct horse battery staple", h); err != nil || !ok {
		t.Fatalf("expected match, got %v %v", ok, err)
	}
	if ok, _ := VerifyPassword("wrong password here", h); ok {
		t.Fatal("expected mismatch")
	}
	if _, err := VerifyPassword("x", "$bcrypt$nope"); err == nil {
		t.Fatal("expected error for malformed hash")
	}
}

func TestLoginLimiter(t *testing.T) {
	clock := time.Unix(0, 0)
	l := NewLoginLimiter(3, time.Minute)
	l.now = func() time.Time { return clock }
	for i := 0; i < 3; i++ {
		if ok, _ := l.Allowed("k"); !ok {
			t.Fatalf("blocked too early at %d", i)
		}
		l.Fail("k")
	}
	ok, wait := l.Allowed("k")
	if ok || wait != time.Minute {
		t.Fatalf("expected block for 1m, got %v %v", ok, wait)
	}
	clock = clock.Add(61 * time.Second)
	if ok, _ := l.Allowed("k"); !ok {
		t.Fatal("still blocked after window")
	}
}

func TestLimiterCountsAttemptsInFlight(t *testing.T) {
	l := NewLoginLimiter(3, time.Minute)
	var releases []func()
	for i := 0; i < 3; i++ {
		ok, _, r := l.Reserve("ip")
		if !ok {
			t.Fatalf("attempt %d refused", i)
		}
		releases = append(releases, r)
	}
	// Three guesses are in progress: a fourth must wait, not race them.
	if ok, wait, _ := l.Reserve("ip"); ok || wait <= 0 {
		t.Fatalf("fourth parallel attempt allowed (wait %v)", wait)
	}
	for _, r := range releases {
		r()
		r() // a second call does nothing
	}
	if ok, _, r := l.Reserve("ip"); !ok {
		t.Fatal("refused after successful attempts released")
	} else {
		r()
	}
}
