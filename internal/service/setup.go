package service

import (
	"context"
	"errors"
	"time"

	"github.com/giorey01/webuniversalbackup/internal/auth"
	"github.com/giorey01/webuniversalbackup/internal/domain"
)

// NeedsSetup reports whether the server has no users yet, so the web app can
// offer to create the first administrator.
func (a *Accounts) NeedsSetup(ctx context.Context) (bool, error) {
	n, err := a.users.CountUsers(ctx)
	return n == 0, err
}

// Setup creates the first administrator and signs them in. It works only while
// the server has no users; afterwards administrators create accounts.
func (a *Accounts) Setup(ctx context.Context, email, password string) (LoginResult, error) {
	email, err := domain.NormalizeEmail(email)
	if err != nil {
		return LoginResult{}, domain.Invalid("invalid_request", "Enter a valid email address, such as name@example.com.")
	}
	if err := domain.ValidatePassword(password); err != nil {
		return LoginResult{}, err
	}
	hash, err := auth.HashPassword(password)
	if err != nil {
		return LoginResult{}, err
	}
	user, err := a.users.CreateFirstAdmin(ctx, email, hash)
	if errors.Is(err, domain.ErrConflict) {
		return LoginResult{}, domain.Conflict("already_set_up", "This server already has users. Sign in instead.")
	}
	if err != nil {
		return LoginResult{}, err
	}
	a.log.Warn("first administrator created from the web app", "user_id", user.ID)
	secret := auth.NewSecret("wubs_")
	expires := time.Now().Add(a.cfg.SessionTTL).UTC()
	if _, err := a.creds.CreateCredential(ctx, user.ID, domain.CredentialSession, "", secret, &expires); err != nil {
		return LoginResult{}, err
	}
	return LoginResult{Token: secret, ExpiresAt: expires, User: user}, nil
}
