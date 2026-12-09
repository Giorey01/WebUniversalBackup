package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"

	"github.com/giorey01/webuniversalbackup/internal/domain"
)

func (s *Store) GetTOTP(ctx context.Context, userID string) (domain.TOTP, error) {
	var t domain.TOTP
	var enabled sql.NullString
	var last int64
	err := s.db.QueryRowContext(ctx,
		`SELECT user_id, secret_sealed, enabled_at, last_step FROM user_totp WHERE user_id = ?`, userID).
		Scan(&t.UserID, &t.SecretSealed, &enabled, &last)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.TOTP{}, ErrNotFound
	}
	if err != nil {
		return domain.TOTP{}, err
	}
	t.EnabledAt, t.LastStep = parseNullTime(enabled), uint64(last)
	return t, nil
}

// SetPendingTOTP stores a new secret awaiting confirmation. It never replaces an
// enabled one: ErrConflict then.
func (s *Store) SetPendingTOTP(ctx context.Context, userID string, sealed []byte) error {
	res, err := s.db.ExecContext(ctx, `
		INSERT INTO user_totp (user_id, secret_sealed) VALUES (?, ?)
		ON CONFLICT (user_id) DO UPDATE SET secret_sealed = excluded.secret_sealed, last_step = 0
		WHERE user_totp.enabled_at IS NULL`, userID, sealed)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrConflict
	}
	return nil
}

func hashCode(code string) []byte {
	h := sha256.Sum256([]byte(code))
	return h[:]
}

// EnableTOTP turns on a pending secret, records the step just used and replaces
// the recovery codes, in one transaction.
func (s *Store) EnableTOTP(ctx context.Context, userID string, step uint64, recoveryCodes []string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := expectOne(tx.ExecContext(ctx,
		`UPDATE user_totp SET enabled_at = ?, last_step = ? WHERE user_id = ? AND enabled_at IS NULL`,
		now(), int64(step), userID)); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM recovery_codes WHERE user_id = ?`, userID); err != nil {
		return err
	}
	for _, c := range recoveryCodes {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO recovery_codes (user_id, code_hash) VALUES (?, ?)`, userID, hashCode(c)); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// DisableTOTP removes the secret and the recovery codes.
func (s *Store) DisableTOTP(ctx context.Context, userID string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM user_totp WHERE user_id = ?`, userID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM recovery_codes WHERE user_id = ?`, userID); err != nil {
		return err
	}
	return tx.Commit()
}

// AdvanceTOTPStep records a used time step. It returns false if that step, or a
// later one, was already used: the code is a replay.
func (s *Store) AdvanceTOTPStep(ctx context.Context, userID string, step uint64) (bool, error) {
	res, err := s.db.ExecContext(ctx,
		`UPDATE user_totp SET last_step = ? WHERE user_id = ? AND last_step < ?`, int64(step), userID, int64(step))
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

// UseRecoveryCode spends a recovery code. It returns false if the code is unknown or used.
func (s *Store) UseRecoveryCode(ctx context.Context, userID, normalizedCode string) (bool, error) {
	res, err := s.db.ExecContext(ctx,
		`UPDATE recovery_codes SET used_at = ? WHERE user_id = ? AND code_hash = ? AND used_at IS NULL`,
		now(), userID, hashCode(normalizedCode))
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

func (s *Store) CountRecoveryCodes(ctx context.Context, userID string) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM recovery_codes WHERE user_id = ? AND used_at IS NULL`, userID).Scan(&n)
	return n, err
}
