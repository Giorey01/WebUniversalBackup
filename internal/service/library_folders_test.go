package service

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/giorey01/webuniversalbackup/internal/store"
)

func TestUserFoldersNamedAfterEmail(t *testing.T) {
	ctx := context.Background()
	st, err := store.OpenMemory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	root := t.TempDir()
	lib := NewLibrary(st, root, slog.New(slog.NewTextHandler(io.Discard, nil)))
	lib.SetUsers(st)
	g, _ := st.CreateUser(ctx, "giulia@example.com", "x", false)
	m, _ := st.CreateUser(ctx, "marco@example.com", "x", false)

	// An old folder named after the id is renamed, with its files.
	old := filepath.Join(root, g.ID, "Pixel 8", "Foto")
	if err := os.MkdirAll(old, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(old, "a.jpg"), []byte("a"), 0o600); err != nil {
		t.Fatal(err)
	}
	lib.MigrateUserFolders(ctx, []string{g.ID, m.ID})
	if b, err := os.ReadFile(filepath.Join(root, "giulia@example.com", "Pixel 8", "Foto", "a.jpg")); err != nil || string(b) != "a" {
		t.Fatalf("not renamed: %v %q", err, b)
	}
	if _, err := os.Stat(filepath.Join(root, g.ID)); !os.IsNotExist(err) {
		t.Fatalf("old folder still there: %v", err)
	}
	// A user without an id folder gets nothing until first used.
	if _, err := os.Stat(filepath.Join(root, "marco@example.com")); !os.IsNotExist(err) {
		t.Fatalf("folder made too early: %v", err)
	}
	dir, err := lib.UserFolder(ctx, m.ID)
	if err != nil || dir != filepath.Join(root, "marco@example.com") {
		t.Fatalf("folder: %q %v", dir, err)
	}
	if readOwner(dir) != m.ID {
		t.Fatalf("owner file missing")
	}

	// Deleting a user finds the folder by its owner file, even once the user is gone.
	fresh := NewLibrary(st, root, slog.New(slog.NewTextHandler(io.Discard, nil)))
	fresh.SetUsers(st)
	if err := fresh.RemoveUserData(ctx, g.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "giulia@example.com")); !os.IsNotExist(err) {
		t.Fatalf("folder not removed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "marco@example.com")); err != nil {
		t.Fatalf("other user's folder removed: %v", err)
	}
}

func TestUserFolderName(t *testing.T) {
	for in, want := range map[string]string{
		"a@b.it":    "a@b.it",
		"a/b@c.it":  "a_b@c.it",
		".x@y.it":   "_.x@y.it",
		"a\\b@c.it": "a_b@c.it",
	} {
		if got := userFolderName(in); got != want {
			t.Errorf("%q → %q, want %q", in, got, want)
		}
	}
}
