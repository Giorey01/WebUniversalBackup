package domain

import "testing"

func TestValidatePassword(t *testing.T) {
	if ValidatePassword("short") == nil {
		t.Fatal("short password accepted")
	}
	if ValidatePassword("long enough password") != nil {
		t.Fatal("valid password rejected")
	}
}

func TestNormalizeEmail(t *testing.T) {
	if e, err := NormalizeEmail("  Giulia@Example.COM "); err != nil || e != "giulia@example.com" {
		t.Fatalf("got %q %v", e, err)
	}
	for _, bad := range []string{"", "nope", "Giulia <g@example.com>"} {
		if _, err := NormalizeEmail(bad); err == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
}
