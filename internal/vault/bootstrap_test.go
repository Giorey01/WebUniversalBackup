package vault

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var errNoSetting = errors.New("no setting")

type memSettings map[string][]byte

func (m memSettings) GetSetting(_ context.Context, k string) ([]byte, error) {
	if v, ok := m[k]; ok {
		return v, nil
	}
	return nil, errNoSetting
}
func (m memSettings) SetSetting(_ context.Context, k string, v []byte) error { m[k] = v; return nil }

func TestOpenOrCreate(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	key := filepath.Join(dir, "master.key")
	db := memSettings{}

	if _, created, err := OpenOrCreate(ctx, key, db, errNoSetting); err != nil || !created {
		t.Fatalf("first start: %v %v", created, err)
	}
	if _, created, err := OpenOrCreate(ctx, key, db, errNoSetting); err != nil || created {
		t.Fatalf("second start: %v %v", created, err)
	}
	// Key file lost: refuse instead of making a new one.
	os.Chmod(key, 0o600)
	os.Remove(key)
	if _, _, err := OpenOrCreate(ctx, key, db, errNoSetting); err == nil || !strings.Contains(err.Error(), "missing") {
		t.Fatalf("missing key: %v", err)
	}
	if _, err := os.Stat(key); err == nil {
		t.Fatal("a new key was created over a database that expects the old one")
	}
	// Another key: refuse.
	if _, err := Create(key); err != nil {
		t.Fatal(err)
	}
	if _, _, err := OpenOrCreate(ctx, key, db, errNoSetting); err == nil || !strings.Contains(err.Error(), "does not match") {
		t.Fatalf("wrong key: %v", err)
	}
}
