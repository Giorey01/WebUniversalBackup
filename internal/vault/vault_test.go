package vault

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestSealOpen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "keys", "master.key")
	if _, err := Load(path); !errors.Is(err, ErrNoKeyFile) {
		t.Fatalf("missing file: %v", err)
	}
	v, err := Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Create(path); err == nil {
		t.Fatal("Create overwrote an existing key")
	}
	if st, _ := os.Stat(path); st.Mode().Perm() != 0o400 {
		t.Fatalf("key file mode %v", st.Mode().Perm())
	}
	sealed := v.Seal([]byte("secret"), "ctx:a")
	v2, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if pt, err := v2.Open(sealed, "ctx:a"); err != nil || string(pt) != "secret" {
		t.Fatalf("open: %q %v", pt, err)
	}
	if _, err := v2.Open(sealed, "ctx:b"); !errors.Is(err, ErrSealed) {
		t.Fatal("opened with the wrong context")
	}
	sealed[len(sealed)-1] ^= 1
	if _, err := v2.Open(sealed, "ctx:a"); !errors.Is(err, ErrSealed) {
		t.Fatal("opened tampered data")
	}
	other, _ := Create(filepath.Join(t.TempDir(), "k"))
	if _, err := other.Open(v.Seal([]byte("x"), "c"), "c"); !errors.Is(err, ErrSealed) {
		t.Fatal("opened with another key")
	}
}
