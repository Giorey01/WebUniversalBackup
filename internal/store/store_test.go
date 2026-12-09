package store

import (
	"context"
	"github.com/giorey01/webuniversalbackup/internal/domain"
	"path/filepath"
	"testing"
)

func TestInterruptedJobsAfterRestart(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "wub.db")
	st, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	u, err := st.CreateUser(ctx, "a@example.com", "x", false)
	if err != nil {
		t.Fatal(err)
	}
	running, _, _ := st.CreateJob(ctx, u.ID, "k", nil, "")
	queued, _, _ := st.CreateJob(ctx, u.ID, "k", nil, "")
	if j, err := st.ClaimNextJob(ctx); err != nil || j.ID != running.ID {
		t.Fatalf("claim: %v %v", j.ID, err)
	}
	st.Close()

	// Reopen as a fresh process would, migrations included.
	st, err = Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if n, err := st.MarkInterrupted(ctx); err != nil || n != 1 {
		t.Fatalf("mark interrupted: %d %v", n, err)
	}
	if j, _ := st.GetJob(ctx, running.ID); j.Status != domain.JobInterrupted || j.Error == "" || j.FinishedAt == nil {
		t.Fatalf("running job after restart: %+v", j)
	}
	if j, _ := st.GetJob(ctx, queued.ID); j.Status != domain.JobQueued {
		t.Fatalf("queued job after restart: %s", j.Status)
	}
}

func TestFinishedJobsStayFinished(t *testing.T) {
	ctx := context.Background()
	st, err := OpenMemory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	u, _ := st.CreateUser(ctx, "a@example.com", "x", false)
	j, _, _ := st.CreateJob(ctx, u.ID, "k", nil, "")
	if _, err := st.ClaimNextJob(ctx); err != nil {
		t.Fatal(err)
	}
	if err := st.FinishJob(ctx, j.ID, domain.JobSucceeded, []byte(`{}`), ""); err != nil {
		t.Fatal(err)
	}
	if err := st.FinishJob(ctx, j.ID, domain.JobFailed, nil, "late"); err != nil {
		t.Fatal(err)
	}
	if s, _ := st.RequestCancel(ctx, u.ID, j.ID); s != domain.JobSucceeded {
		t.Fatalf("cancel changed a finished job to %s", s)
	}
	if _, err := st.ClaimNextJob(ctx); err != ErrNotFound {
		t.Fatalf("empty queue: %v", err)
	}
}
