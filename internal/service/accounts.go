package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"strings"
	"time"

	"github.com/giorey01/webuniversalbackup/internal/auth"
	"github.com/giorey01/webuniversalbackup/internal/domain"
)

// UserRepository stores user accounts.
type UserRepository interface {
	CreateUser(ctx context.Context, email, passwordHash string, isAdmin bool) (domain.User, error)
	UserByEmail(ctx context.Context, email string) (domain.User, error)
	UserByID(ctx context.Context, id string) (domain.User, error)
	ListUsers(ctx context.Context) ([]domain.User, error)
	// ApplyUserChange applies all of a change or nothing; domain.ErrLastAdmin if it
	// would leave no active administrator.
	ApplyUserChange(ctx context.Context, userID string, ch domain.UserChange) error
	// DeleteUser returns domain.ErrLastAdmin like ApplyUserChange.
	DeleteUser(ctx context.Context, userID string) error
	CountUsers(ctx context.Context) (int, error)
	// CreateFirstAdmin succeeds only while there are no users (domain.ErrConflict otherwise).
	CreateFirstAdmin(ctx context.Context, email, passwordHash string) (domain.User, error)
}

// CredentialRepository stores sessions and API tokens by the hash of their secret.
type CredentialRepository interface {
	CreateCredential(ctx context.Context, userID, kind, name, secret string, expiresAt *time.Time) (domain.Credential, error)
	// Authenticate returns domain.ErrNotFound for unknown or expired secrets and disabled users.
	Authenticate(ctx context.Context, secret string) (domain.Credential, domain.User, error)
	ListCredentials(ctx context.Context, userID, kind string) ([]domain.Credential, error)
	DeleteCredential(ctx context.Context, userID, kind, id string) error
	// DeleteSessions ends a user's sessions except keepID; API tokens stay.
	DeleteSessions(ctx context.Context, userID, keepID string) error
	DeleteExpiredCredentials(ctx context.Context) error
}

// UserDataRemover deletes what a user stored outside the database, such as their
// backup repository, when the user is deleted.
type UserDataRemover interface {
	RemoveUserData(ctx context.Context, userID string) error
}

type AccountsConfig struct {
	SessionTTL time.Duration
	// MaxLoginFails is the number of failed sign-ins allowed per client IP in 15
	// minutes. Per account, from any IP, the limit is 10 times that: enough to stop
	// distributed guessing, too many for a stranger to lock the owner out casually.
	MaxLoginFails int
	// Issuer names this server in authenticator apps.
	Issuer string
}

const (
	loginWindow    = 15 * time.Minute
	acctFailFactor = 10
)

// AccountsDeps are the ports Accounts needs. MFA and Sealer may be nil, which
// turns two-factor authentication off (useful in tests of other features).
type AccountsDeps struct {
	Users  UserRepository
	Creds  CredentialRepository
	MFA    MFAStore
	Sealer Sealer
}

// Accounts handles sign-in, sessions, API tokens, two-factor authentication and
// user administration.
type Accounts struct {
	users    UserRepository
	creds    CredentialRepository
	mfa      MFAStore
	sealer   Sealer
	removers []UserDataRemover
	cfg      AccountsConfig
	log      *slog.Logger

	ipLimiter   *auth.LoginLimiter
	acctLimiter *auth.LoginLimiter
}

func NewAccounts(deps AccountsDeps, cfg AccountsConfig, log *slog.Logger) *Accounts {
	if cfg.MaxLoginFails < 1 {
		cfg.MaxLoginFails = 5
	}
	if cfg.Issuer == "" {
		cfg.Issuer = "WebUniversalBackup"
	}
	return &Accounts{
		users: deps.Users, creds: deps.Creds, mfa: deps.MFA, sealer: deps.Sealer, cfg: cfg, log: log,
		ipLimiter:   auth.NewLoginLimiter(cfg.MaxLoginFails, loginWindow),
		acctLimiter: auth.NewLoginLimiter(cfg.MaxLoginFails*acctFailFactor, loginWindow),
	}
}

// OnUserDeleted registers a remover called after a user is deleted.
func (a *Accounts) OnUserDeleted(r UserDataRemover) { a.removers = append(a.removers, r) }

type LoginInput struct {
	Email    string
	Password string
	ClientIP string
	// With two-factor authentication on, one of these is required.
	TOTPCode     string
	RecoveryCode string
}

type LoginResult struct {
	Token     string
	ExpiresAt time.Time
	User      domain.User
}

var errBadLogin = domain.Unauthenticated("invalid_credentials", "The email or password is wrong.")

func (a *Accounts) Login(ctx context.Context, in LoginInput) (LoginResult, error) {
	email, err := domain.NormalizeEmail(in.Email)
	if err != nil || in.Password == "" || len(in.Password) > 4*domain.MaxPasswordLength {
		return LoginResult{}, domain.Invalid("invalid_request", "Send an email address and a password.")
	}
	release, err := a.checkThrottle(in.ClientIP, email)
	if err != nil {
		return LoginResult{}, err
	}
	defer release()
	user, err := a.users.UserByEmail(ctx, email)
	if errors.Is(err, domain.ErrNotFound) {
		auth.BurnTime(in.Password) // same timing whether or not the account exists
		a.recordFailure(in.ClientIP, email)
		return LoginResult{}, errBadLogin
	}
	if err != nil {
		return LoginResult{}, err
	}
	ok, err := auth.VerifyPassword(in.Password, user.PasswordHash)
	if err != nil {
		return LoginResult{}, err
	}
	if !ok {
		a.recordFailure(in.ClientIP, email)
		return LoginResult{}, errBadLogin
	}
	if user.Disabled() {
		return LoginResult{}, domain.Forbidden("account_disabled", "This account is disabled. Ask an administrator to enable it.")
	}
	if user.TOTPEnabled {
		if err := a.checkSecondFactor(ctx, user, in.TOTPCode, in.RecoveryCode, in.ClientIP, email); err != nil {
			return LoginResult{}, err
		}
	}
	a.acctLimiter.Reset(email)

	secret := auth.NewSecret("wubs_")
	expires := time.Now().Add(a.cfg.SessionTTL).UTC()
	if _, err := a.creds.CreateCredential(ctx, user.ID, domain.CredentialSession, "", secret, &expires); err != nil {
		return LoginResult{}, err
	}
	return LoginResult{Token: secret, ExpiresAt: expires, User: user}, nil
}

// checkThrottle reserves an attempt on both limiters (per IP and per account).
// The caller defers release, after recordFailure when the attempt failed.
func (a *Accounts) checkThrottle(ip, email string) (release func(), err error) {
	var releases []func()
	release = func() {
		for _, r := range releases {
			r()
		}
	}
	for _, l := range []struct {
		lim *auth.LoginLimiter
		key string
	}{{a.ipLimiter, ip}, {a.acctLimiter, email}} {
		ok, wait, r := l.lim.Reserve(l.key)
		if !ok {
			release()
			return func() {}, domain.TooManyRequests("too_many_attempts",
				fmt.Sprintf("Too many failed sign-ins. Try again in %d minutes.", int(math.Ceil(wait.Minutes()))), wait)
		}
		releases = append(releases, r)
	}
	return release, nil
}

func (a *Accounts) recordFailure(ip, email string) {
	a.ipLimiter.Fail(ip)
	a.acctLimiter.Fail(email)
	a.log.Info("failed sign-in", "ip", ip)
}

var errBadToken = domain.Unauthenticated("unauthorized", "The token is invalid or has expired. Sign in again.")

// Authenticate resolves a bearer secret to the principal it belongs to.
func (a *Accounts) Authenticate(ctx context.Context, secret string) (domain.Principal, error) {
	cred, user, err := a.creds.Authenticate(ctx, secret)
	if errors.Is(err, domain.ErrNotFound) {
		return domain.Principal{}, errBadToken
	}
	if err != nil {
		return domain.Principal{}, err
	}
	return domain.Principal{User: user, Credential: cred}, nil
}

// Logout ends the session used for the request. With an API token it does nothing.
func (a *Accounts) Logout(ctx context.Context, p domain.Principal) error {
	if p.Credential.Kind != domain.CredentialSession {
		return nil
	}
	err := a.creds.DeleteCredential(ctx, p.User.ID, domain.CredentialSession, p.Credential.ID)
	if errors.Is(err, domain.ErrNotFound) {
		return nil
	}
	return err
}

// ChangePassword replaces the user's password and ends their other sessions.
// API tokens keep working. Wrong current passwords count as failed sign-ins, so a
// stolen session cannot be used to guess the password.
func (a *Accounts) ChangePassword(ctx context.Context, p domain.Principal, current, next, clientIP string) error {
	if err := domain.ValidatePassword(next); err != nil {
		return err
	}
	release, err := a.checkThrottle(clientIP, p.User.Email)
	if err != nil {
		return err
	}
	defer release()
	ok, err := auth.VerifyPassword(current, p.User.PasswordHash)
	if err != nil {
		return err
	}
	if !ok {
		a.recordFailure(clientIP, p.User.Email)
		return domain.Forbidden("invalid_credentials", "The current password is wrong.")
	}
	hash, err := auth.HashPassword(next)
	if err != nil {
		return err
	}
	keep := ""
	if p.Credential.Kind == domain.CredentialSession {
		keep = p.Credential.ID
	}
	// Password and session revocation together: never a new password with the
	// old sessions still valid.
	if err := a.users.ApplyUserChange(ctx, p.User.ID, domain.UserChange{PasswordHash: hash, EndSessions: true, KeepSession: keep}); err != nil {
		return err
	}
	a.log.Info("password changed", "user_id", p.User.ID)
	return nil
}

// ListSessions returns the user's unexpired sessions.
func (a *Accounts) ListSessions(ctx context.Context, p domain.Principal) ([]domain.Credential, error) {
	all, err := a.creds.ListCredentials(ctx, p.User.ID, domain.CredentialSession)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	out := all[:0]
	for _, c := range all {
		if !c.Expired(now) {
			out = append(out, c)
		}
	}
	return out, nil
}

func (a *Accounts) EndSession(ctx context.Context, p domain.Principal, id string) error {
	err := a.creds.DeleteCredential(ctx, p.User.ID, domain.CredentialSession, id)
	if errors.Is(err, domain.ErrNotFound) {
		return domain.NotFound("You have no session with this id.")
	}
	return err
}

func (a *Accounts) ListTokens(ctx context.Context, p domain.Principal) ([]domain.Credential, error) {
	return a.creds.ListCredentials(ctx, p.User.ID, domain.CredentialAPIToken)
}

// NewToken is a freshly created API token; Secret is shown to the user only once.
type NewToken struct {
	domain.Credential
	Secret string
}

func (a *Accounts) CreateToken(ctx context.Context, p domain.Principal, name string, expiresInDays *int) (NewToken, error) {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 100 {
		return NewToken{}, domain.Invalid("invalid_request", `Give the token a name of 1 to 100 characters, such as "laptop agent".`)
	}
	var expires *time.Time
	if expiresInDays != nil {
		if *expiresInDays < 1 || *expiresInDays > 3650 {
			return NewToken{}, domain.Invalid("invalid_request", "expires_in_days must be between 1 and 3650.")
		}
		t := time.Now().AddDate(0, 0, *expiresInDays).UTC()
		expires = &t
	}
	secret := auth.NewSecret("wubt_")
	cred, err := a.creds.CreateCredential(ctx, p.User.ID, domain.CredentialAPIToken, name, secret, expires)
	if err != nil {
		return NewToken{}, err
	}
	return NewToken{Credential: cred, Secret: secret}, nil
}

func (a *Accounts) RevokeToken(ctx context.Context, p domain.Principal, id string) error {
	err := a.creds.DeleteCredential(ctx, p.User.ID, domain.CredentialAPIToken, id)
	if errors.Is(err, domain.ErrNotFound) {
		return domain.NotFound("You have no API token with this id.")
	}
	return err
}

// CleanUp removes expired credentials and stale throttling entries. Call periodically.
func (a *Accounts) CleanUp(ctx context.Context) error {
	a.ipLimiter.Sweep()
	a.acctLimiter.Sweep()
	return a.creds.DeleteExpiredCredentials(ctx)
}
