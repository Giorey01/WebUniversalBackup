package service

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/giorey01/webuniversalbackup/internal/auth"
	"github.com/giorey01/webuniversalbackup/internal/domain"
)

// fakeUsers and fakeCreds are in-memory repositories, enough to test the service
// logic without SQLite.
type fakeUsers struct {
	byID  map[string]domain.User
	creds *fakeCreds // records sessions ended by ApplyUserChange
}

func (f *fakeUsers) CreateUser(_ context.Context, email, hash string, admin bool) (domain.User, error) {
	for _, u := range f.byID {
		if u.Email == email {
			return domain.User{}, domain.ErrConflict
		}
	}
	u := domain.User{ID: email, Email: email, PasswordHash: hash, IsAdmin: admin}
	f.byID[u.ID] = u
	return u, nil
}
func (f *fakeUsers) UserByEmail(_ context.Context, email string) (domain.User, error) {
	for _, u := range f.byID {
		if u.Email == email {
			return u, nil
		}
	}
	return domain.User{}, domain.ErrNotFound
}
func (f *fakeUsers) UserByID(_ context.Context, id string) (domain.User, error) {
	if u, ok := f.byID[id]; ok {
		return u, nil
	}
	return domain.User{}, domain.ErrNotFound
}
func (f *fakeUsers) ListUsers(context.Context) ([]domain.User, error) { return nil, nil }
func (f *fakeUsers) CountUsers(context.Context) (int, error)          { return len(f.byID), nil }
func (f *fakeUsers) CreateFirstAdmin(ctx context.Context, email, hash string) (domain.User, error) {
	if len(f.byID) > 0 {
		return domain.User{}, domain.ErrConflict
	}
	return f.CreateUser(ctx, email, hash, true)
}
func (f *fakeUsers) update(id string, fn func(*domain.User)) error {
	u, ok := f.byID[id]
	if !ok {
		return domain.ErrNotFound
	}
	fn(&u)
	f.byID[id] = u
	return nil
}
func (f *fakeUsers) ApplyUserChange(_ context.Context, id string, ch domain.UserChange) error {
	err := f.update(id, func(u *domain.User) {
		if ch.IsAdmin != nil {
			u.IsAdmin = *ch.IsAdmin
		}
		if ch.Disabled != nil {
			u.DisabledAt = nil
			if *ch.Disabled {
				t := time.Now()
				u.DisabledAt = &t
			}
		}
		if ch.PasswordHash != "" {
			u.PasswordHash = ch.PasswordHash
		}
	})
	if err == nil && ch.EndSessions && f.creds != nil {
		f.creds.sessionsDeleted = append(f.creds.sessionsDeleted, id)
	}
	return err
}
func (f *fakeUsers) DeleteUser(_ context.Context, id string) error {
	if _, ok := f.byID[id]; !ok {
		return domain.ErrNotFound
	}
	delete(f.byID, id)
	return nil
}

type fakeCreds struct {
	CredentialRepository // methods not overridden panic if called
	created              int
	sessionsDeleted      []string
}

func (f *fakeCreds) CreateCredential(_ context.Context, userID, kind, name, _ string, exp *time.Time) (domain.Credential, error) {
	f.created++
	return domain.Credential{ID: "c", UserID: userID, Kind: kind, Name: name, ExpiresAt: exp}, nil
}

type removerFunc func(string) error

func (r removerFunc) RemoveUserData(_ context.Context, id string) error { return r(id) }

func newTestAccounts(t *testing.T) (*Accounts, *fakeUsers, *fakeCreds) {
	users := &fakeUsers{byID: map[string]domain.User{}}
	creds := &fakeCreds{}
	users.creds = creds
	a := NewAccounts(AccountsDeps{Users: users, Creds: creds}, AccountsConfig{SessionTTL: time.Hour, MaxLoginFails: 2},
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	return a, users, creds
}

func kindOf(err error) domain.Kind {
	if e, ok := domain.AsError(err); ok {
		return e.Kind
	}
	return 0
}

func TestLoginThrottlesUnknownAccountsToo(t *testing.T) {
	a, _, creds := newTestAccounts(t)
	ctx := context.Background()
	in := LoginInput{Email: "ghost@example.com", Password: "whatever whatever", ClientIP: "1.2.3.4"}
	for i := 0; i < 2; i++ {
		if _, err := a.Login(ctx, in); kindOf(err) != domain.KindUnauthenticated {
			t.Fatalf("attempt %d: %v", i, err)
		}
	}
	if _, err := a.Login(ctx, in); kindOf(err) != domain.KindTooManyRequests {
		t.Fatalf("expected throttling, got %v", err)
	}
	if creds.created != 0 {
		t.Fatal("a session was created")
	}
}

func TestAdminRulesAndUserDataRemoval(t *testing.T) {
	a, users, creds := newTestAccounts(t)
	ctx := context.Background()
	admin, err := a.CreateUserFromConsole(ctx, CreateUserInput{Email: "admin@example.com", Password: "admin password 1", IsAdmin: true})
	if err != nil {
		t.Fatal(err)
	}
	g, _ := a.CreateUserFromConsole(ctx, CreateUserInput{Email: "g@example.com", Password: "giulia password 1"})
	actor := domain.Principal{User: admin}
	plain := domain.Principal{User: g}

	if _, err := a.CreateUser(ctx, plain, CreateUserInput{Email: "x@example.com", Password: "x password 12345"}); kindOf(err) != domain.KindForbidden {
		t.Fatalf("non-admin created a user: %v", err)
	}
	if _, err := a.CreateUser(ctx, actor, CreateUserInput{Email: "g@example.com", Password: "giulia password 1"}); kindOf(err) != domain.KindConflict {
		t.Fatalf("duplicate: %v", err)
	}
	no := false
	if _, err := a.UpdateUser(ctx, actor, admin.ID, UpdateUserInput{IsAdmin: &no}); kindOf(err) != domain.KindConflict {
		t.Fatalf("self demotion: %v", err)
	}
	pw := "brand new password"
	if _, err := a.UpdateUser(ctx, actor, g.ID, UpdateUserInput{Password: &pw}); err != nil {
		t.Fatal(err)
	}
	if ok, _ := auth.VerifyPassword(pw, users.byID[g.ID].PasswordHash); !ok || len(creds.sessionsDeleted) != 1 {
		t.Fatal("password reset did not apply or did not end sessions")
	}

	var removed []string
	a.OnUserDeleted(removerFunc(func(id string) error { removed = append(removed, id); return errors.New("disk busy") }))
	if err := a.DeleteUser(ctx, actor, g.ID); err != nil {
		t.Fatalf("delete must succeed even if data removal fails: %v", err)
	}
	if len(removed) != 1 || removed[0] != g.ID {
		t.Fatalf("remover not called: %v", removed)
	}
}
