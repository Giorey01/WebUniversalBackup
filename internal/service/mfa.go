package service

import (
	"context"
	"errors"

	"github.com/giorey01/webuniversalbackup/internal/auth"
	"github.com/giorey01/webuniversalbackup/internal/domain"
)

// MFAStore keeps TOTP secrets and recovery codes (internal/store).
type MFAStore interface {
	GetTOTP(ctx context.Context, userID string) (domain.TOTP, error)
	SetPendingTOTP(ctx context.Context, userID string, sealed []byte) error
	EnableTOTP(ctx context.Context, userID string, step uint64, recoveryCodes []string) error
	DisableTOTP(ctx context.Context, userID string) error
	AdvanceTOTPStep(ctx context.Context, userID string, step uint64) (bool, error)
	UseRecoveryCode(ctx context.Context, userID, normalizedCode string) (bool, error)
	CountRecoveryCodes(ctx context.Context, userID string) (int, error)
}

const recoveryCodeCount = 10

func totpContext(userID string) string { return "totp-secret:" + userID }

var errMFAUnavailable = domain.Unavailable("mfa_unavailable", "Two-factor authentication is not available on this server.")

func (a *Accounts) secret(t domain.TOTP) ([]byte, error) {
	return a.sealer.Open(t.SecretSealed, totpContext(t.UserID))
}

// verifyCode accepts a current TOTP code (once) or an unused recovery code.
func (a *Accounts) verifyCode(ctx context.Context, userID, totpCode, recoveryCode string) (bool, error) {
	if a.mfa == nil {
		return false, errMFAUnavailable
	}
	if recoveryCode != "" {
		return a.mfa.UseRecoveryCode(ctx, userID, auth.NormalizeRecoveryCode(recoveryCode))
	}
	t, err := a.mfa.GetTOTP(ctx, userID)
	if errors.Is(err, domain.ErrNotFound) || (err == nil && !t.Enabled()) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	secret, err := a.secret(t)
	if err != nil {
		return false, err
	}
	step, ok := auth.VerifyTOTP(secret, totpCode, now(), t.LastStep)
	if !ok {
		return false, nil
	}
	// Atomic: of two requests with the same code, only one wins.
	return a.mfa.AdvanceTOTPStep(ctx, userID, step)
}

func (a *Accounts) checkSecondFactor(ctx context.Context, user domain.User, totpCode, recoveryCode, ip, email string) error {
	if totpCode == "" && recoveryCode == "" {
		// The password was right: not a failure, the client asks for the code next.
		return domain.Unauthenticated("mfa_required",
			"Enter the 6-digit code from your authenticator app (totp_code), or a recovery code (recovery_code).")
	}
	ok, err := a.verifyCode(ctx, user.ID, totpCode, recoveryCode)
	if err != nil {
		return err
	}
	if !ok {
		a.recordFailure(ip, email)
		return domain.Unauthenticated("invalid_mfa_code", "The code is wrong or was already used.")
	}
	return nil
}

// reauthenticate checks the password again before a sensitive change, throttled
// like sign-in.
func (a *Accounts) reauthenticate(p domain.Principal, password, ip string) error {
	release, err := a.checkThrottle(ip, p.User.Email)
	if err != nil {
		return err
	}
	defer release()
	ok, err := auth.VerifyPassword(password, p.User.PasswordHash)
	if err != nil {
		return err
	}
	if !ok {
		a.recordFailure(ip, p.User.Email)
		return domain.Forbidden("invalid_credentials", "The password is wrong.")
	}
	return nil
}

// TOTPSetup is what the user needs to add the account to an authenticator app.
type TOTPSetup struct {
	Secret string // base32, to type in by hand
	URL    string // otpauth://, to show as a QR code
}

// BeginTOTP creates a new secret. It takes effect only after ConfirmTOTP.
func (a *Accounts) BeginTOTP(ctx context.Context, p domain.Principal, password, ip string) (TOTPSetup, error) {
	if a.mfa == nil {
		return TOTPSetup{}, errMFAUnavailable
	}
	if err := a.reauthenticate(p, password, ip); err != nil {
		return TOTPSetup{}, err
	}
	secret := auth.NewTOTPSecret()
	err := a.mfa.SetPendingTOTP(ctx, p.User.ID, a.sealer.Seal(secret, totpContext(p.User.ID)))
	if errors.Is(err, domain.ErrConflict) {
		return TOTPSetup{}, domain.Conflict("mfa_enabled", "Two-factor authentication is already on. Turn it off first to change the app.")
	}
	if err != nil {
		return TOTPSetup{}, err
	}
	return TOTPSetup{Secret: auth.TOTPSecretText(secret), URL: auth.TOTPURL(a.cfg.Issuer, p.User.Email, secret)}, nil
}

// ConfirmTOTP turns two-factor authentication on with a first code from the app
// and returns the recovery codes, shown only this once.
func (a *Accounts) ConfirmTOTP(ctx context.Context, p domain.Principal, code string) ([]string, error) {
	if a.mfa == nil {
		return nil, errMFAUnavailable
	}
	t, err := a.mfa.GetTOTP(ctx, p.User.ID)
	if errors.Is(err, domain.ErrNotFound) {
		return nil, domain.Conflict("mfa_not_started", "Start with POST /v1/me/totp to get a secret first.")
	}
	if err != nil {
		return nil, err
	}
	if t.Enabled() {
		return nil, domain.Conflict("mfa_enabled", "Two-factor authentication is already on.")
	}
	secret, err := a.secret(t)
	if err != nil {
		return nil, err
	}
	step, ok := auth.VerifyTOTP(secret, code, now(), 0)
	if !ok {
		return nil, domain.Invalid("invalid_mfa_code", "The code is wrong. Check that the phone's clock is right and try the next code.")
	}
	codes := auth.NewRecoveryCodes(recoveryCodeCount)
	normalized := make([]string, len(codes))
	for i, c := range codes {
		normalized[i] = auth.NormalizeRecoveryCode(c)
	}
	if err := a.mfa.EnableTOTP(ctx, p.User.ID, step, normalized); err != nil {
		return nil, err
	}
	a.log.Info("two-factor authentication enabled", "user_id", p.User.ID)
	return codes, nil
}

// DisableTOTP turns two-factor authentication off; it needs the password and a code.
func (a *Accounts) DisableTOTP(ctx context.Context, p domain.Principal, password, totpCode, recoveryCode, ip string) error {
	if a.mfa == nil {
		return errMFAUnavailable
	}
	if !p.User.TOTPEnabled {
		return domain.Conflict("mfa_not_enabled", "Two-factor authentication is not on.")
	}
	if err := a.reauthenticate(p, password, ip); err != nil {
		return err
	}
	ok, err := a.verifyCode(ctx, p.User.ID, totpCode, recoveryCode)
	if err != nil {
		return err
	}
	if !ok {
		a.recordFailure(ip, p.User.Email)
		return domain.Forbidden("invalid_mfa_code", "The code is wrong or was already used.")
	}
	if err := a.mfa.DisableTOTP(ctx, p.User.ID); err != nil {
		return err
	}
	a.log.Info("two-factor authentication disabled", "user_id", p.User.ID)
	return nil
}

// TOTPStatus tells whether 2FA is on and how many recovery codes are left.
func (a *Accounts) TOTPStatus(ctx context.Context, p domain.Principal) (enabled bool, recoveryCodesLeft int, err error) {
	if a.mfa == nil || !p.User.TOTPEnabled {
		return false, 0, nil
	}
	n, err := a.mfa.CountRecoveryCodes(ctx, p.User.ID)
	return true, n, err
}
