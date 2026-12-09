package auth

import (
	"strings"
	"testing"
	"time"
)

// RFC 6238 Appendix B, SHA-1 vectors (8 digits there; the last 6 digits must match).
func TestTOTPVectors(t *testing.T) {
	secret := []byte("12345678901234567890")
	for unix, want := range map[int64]string{59: "94287082", 1111111109: "07081804", 1234567890: "89005924", 2000000000: "69279037"} {
		if got := TOTPCode(secret, uint64(unix)/30); got != want[2:] {
			t.Errorf("t=%d: got %s want %s", unix, got, want[2:])
		}
	}
}

func TestVerifyTOTP(t *testing.T) {
	secret := NewTOTPSecret()
	now := time.Unix(1_700_000_000, 0)
	step := uint64(now.Unix()) / 30
	code := TOTPCode(secret, step)
	got, ok := VerifyTOTP(secret, code, now, 0)
	if !ok || got != step {
		t.Fatalf("current code rejected")
	}
	if _, ok := VerifyTOTP(secret, code, now, got); ok {
		t.Fatal("replayed code accepted")
	}
	if _, ok := VerifyTOTP(secret, TOTPCode(secret, step-1), now, 0); !ok {
		t.Fatal("previous step (clock skew) rejected")
	}
	if _, ok := VerifyTOTP(secret, TOTPCode(secret, step-3), now, 0); ok {
		t.Fatal("old code accepted")
	}
	if _, ok := VerifyTOTP(secret, "12345", now, 0); ok {
		t.Fatal("short code accepted")
	}
	if u := TOTPURL("WebUniversalBackup", "g@example.com", secret); !strings.HasPrefix(u, "otpauth://totp/WebUniversalBackup:g@example.com?") {
		t.Fatalf("url %s", u)
	}
}

func TestRecoveryCodes(t *testing.T) {
	codes := NewRecoveryCodes(10)
	seen := map[string]bool{}
	for _, c := range codes {
		if len(c) != 14 || seen[c] {
			t.Fatalf("bad or duplicate code %q", c)
		}
		seen[c] = true
	}
	if NormalizeRecoveryCode(" K3MF-9qz2 x7ta ") != "k3mf9qz2x7ta" {
		t.Fatal("normalize")
	}
}
