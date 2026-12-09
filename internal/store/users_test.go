package store

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/giorey01/webuniversalbackup/internal/domain"
)

func openTest(t *testing.T) *Store {
	t.Helper()
	st, err := OpenMemory(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

// A refused change leaves nothing behind: the password is not changed alone.
func TestApplyUserChangeIsAllOrNothing(t *testing.T) {
	st := openTest(t)
	ctx := context.Background()
	admin, _ := st.CreateUser(ctx, "a@example.com", "old-hash", true)
	no := false
	err := st.ApplyUserChange(ctx, admin.ID, domain.UserChange{IsAdmin: &no, PasswordHash: "new-hash", EndSessions: true})
	if !errors.Is(err, domain.ErrLastAdmin) {
		t.Fatalf("err %v", err)
	}
	u, _ := st.UserByID(ctx, admin.ID)
	if !u.IsAdmin || u.PasswordHash != "old-hash" {
		t.Fatalf("partial change applied: %+v", u)
	}
}

// Two administrators removing each other at once: one must be refused.
func TestLastAdminUnderConcurrency(t *testing.T) {
	st := openTest(t)
	ctx := context.Background()
	a, _ := st.CreateUser(ctx, "a@example.com", "h", true)
	b, _ := st.CreateUser(ctx, "b@example.com", "h", true)
	no := false
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i, id := range []string{a.ID, b.ID} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs[i] = st.ApplyUserChange(ctx, id, domain.UserChange{IsAdmin: &no})
		}()
	}
	wg.Wait()
	users, _ := st.ListUsers(ctx)
	admins := 0
	for _, u := range users {
		if u.IsAdmin {
			admins++
		}
	}
	if admins != 1 || (errs[0] == nil) == (errs[1] == nil) {
		t.Fatalf("admins left %d, errors %v", admins, errs)
	}
}

func TestPasswordChangeEndsOtherSessions(t *testing.T) {
	st := openTest(t)
	ctx := context.Background()
	st.CreateUser(ctx, "a@example.com", "h", true)
	u, _ := st.CreateUser(ctx, "u@example.com", "h", false)
	keep, _ := st.CreateCredential(ctx, u.ID, domain.CredentialSession, "", "wubs_keep", nil)
	st.CreateCredential(ctx, u.ID, domain.CredentialSession, "", "wubs_other", nil)
	st.CreateCredential(ctx, u.ID, domain.CredentialAPIToken, "cli", "wubt_token", nil)
	if err := st.ApplyUserChange(ctx, u.ID, domain.UserChange{PasswordHash: "h2", EndSessions: true, KeepSession: keep.ID}); err != nil {
		t.Fatal(err)
	}
	sessions, _ := st.ListCredentials(ctx, u.ID, domain.CredentialSession)
	tokens, _ := st.ListCredentials(ctx, u.ID, domain.CredentialAPIToken)
	if len(sessions) != 1 || sessions[0].ID != keep.ID || len(tokens) != 1 {
		t.Fatalf("sessions %v tokens %v", sessions, tokens)
	}
}

// With no administrator at all (tests, or a server set up by hand), ordinary
// changes still work: the rule only stops removing the last one.
func TestChangesWithoutAdmins(t *testing.T) {
	st := openTest(t)
	ctx := context.Background()
	u, _ := st.CreateUser(ctx, "u@example.com", "h", false)
	if err := st.ApplyUserChange(ctx, u.ID, domain.UserChange{PasswordHash: "h2", EndSessions: true}); err != nil {
		t.Fatal(err)
	}
}
