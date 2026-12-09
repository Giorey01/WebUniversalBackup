package domain

import (
	"errors"
	"fmt"
	"net/mail"
	"strings"
	"time"
	"unicode/utf8"
)

type User struct {
	ID           string
	Email        string
	PasswordHash string
	IsAdmin      bool
	CreatedAt    time.Time
	DisabledAt   *time.Time
	// TOTPEnabled is true when sign-in needs a code from an authenticator app.
	TOTPEnabled bool
}

func (u User) Disabled() bool { return u.DisabledAt != nil }

// Credential kinds. Both are bearer secrets; only their hash is stored.
const (
	CredentialSession  = "session"
	CredentialAPIToken = "api_token"
)

// Credential is a browser session or a named API token. The secret itself is never stored.
type Credential struct {
	ID         string
	UserID     string
	Kind       string
	Name       string
	CreatedAt  time.Time
	ExpiresAt  *time.Time
	LastUsedAt *time.Time
}

func (c Credential) Expired(now time.Time) bool { return c.ExpiresAt != nil && now.After(*c.ExpiresAt) }

// Principal is who made a request: a user and the credential they used.
type Principal struct {
	User       User
	Credential Credential
}

const (
	MinPasswordLength = 12
	MaxPasswordLength = 256
)

// ValidatePassword enforces the password policy.
func ValidatePassword(pw string) error {
	if n := utf8.RuneCountInString(pw); n < MinPasswordLength || n > MaxPasswordLength {
		return Invalid("weak_password",
			fmt.Sprintf("The password must be %d to %d characters long.", MinPasswordLength, MaxPasswordLength))
	}
	return nil
}

// NormalizeEmail validates an address and returns it in canonical (lower-case) form.
func NormalizeEmail(raw string) (string, error) {
	addr, err := mail.ParseAddress(strings.TrimSpace(raw))
	if err != nil || addr.Name != "" || len(addr.Address) > 254 {
		return "", errors.New("enter a valid email address, such as name@example.com")
	}
	return strings.ToLower(addr.Address), nil
}

// TOTP is a user's authenticator-app secret. It protects sign-in once Enabled.
type TOTP struct {
	UserID       string
	SecretSealed []byte
	EnabledAt    *time.Time
	LastStep     uint64 // the last time step used, so no code works twice
}

func (t TOTP) Enabled() bool { return t.EnabledAt != nil }

// UserChange is a set of account changes applied together, in one transaction.
type UserChange struct {
	IsAdmin      *bool
	Disabled     *bool
	PasswordHash string // empty: unchanged
	ResetTOTP    bool   // turn off two-factor authentication and drop recovery codes
	EndSessions  bool   // end the user's sessions, except KeepSession
	KeepSession  string
}

// ErrLastAdmin is returned by stores when a change would leave no active administrator.
var ErrLastAdmin = errors.New("no active administrator would be left")
