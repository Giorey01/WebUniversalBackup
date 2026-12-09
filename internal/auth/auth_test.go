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

func TestValidatePassword(t *testing.T) {
	if ValidatePassword("short") == nil {
		t.Fatal("short password accepted")
	}
	if ValidatePassword("long enough password") != nil {
		t.Fatal("valid password rejected")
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
