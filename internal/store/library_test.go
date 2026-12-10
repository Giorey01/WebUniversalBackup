package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/giorey01/webuniversalbackup/internal/domain"
)

func TestTakenAtForgottenWhenTheFileChanges(t *testing.T) {
	ctx := context.Background()
	st, err := Open(ctx, filepath.Join(t.TempDir(), "wub.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	u, _ := st.CreateUser(ctx, "a@example.com", "h", false)
	f := domain.LibraryFile{UserID: u.ID, Device: "P", Path: "a.jpg", Size: 1, ModTime: time.Now(), SHA256: "aa"}
	get := func() domain.LibraryFile {
		m, err := st.LibraryFiles(ctx, u.ID, "P", []string{"a.jpg"})
		if err != nil {
			t.Fatal(err)
		}
		return m["a.jpg"]
	}
	if err := st.SaveLibraryFile(ctx, f, nil); err != nil {
		t.Fatal(err)
	}
	if g := get(); g.TakenRead || !g.TakenAt.IsZero() {
		t.Fatalf("new file already read: %+v", g)
	}
	taken := time.Date(2020, 5, 6, 7, 8, 9, 0, time.UTC)
	_ = st.SetLibraryTakenAt(ctx, u.ID, "P", "a.jpg", "stale", taken) // read from older content: ignored
	if get().TakenRead {
		t.Fatal("date of other content recorded")
	}
	_ = st.SetLibraryTakenAt(ctx, u.ID, "P", "a.jpg", "aa", taken)
	if g := get(); !g.TakenRead || !g.TakenAt.Equal(taken) {
		t.Fatalf("date: %+v", g)
	}
	_ = st.SaveLibraryFile(ctx, f, nil) // same content again
	if !get().TakenAt.Equal(taken) {
		t.Fatal("date lost though the file did not change")
	}
	f.SHA256 = "bb"
	_ = st.SaveLibraryFile(ctx, f, nil)
	if g := get(); g.TakenRead {
		t.Fatalf("date kept for new content: %+v", g)
	}
	_ = st.SetLibraryTakenAt(ctx, u.ID, "P", "a.jpg", "bb", time.Time{})
	if g := get(); !g.TakenRead || !g.TakenAt.IsZero() {
		t.Fatalf("no date in the file: %+v", g)
	}
}
