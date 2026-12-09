package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"time"

	"github.com/giorey01/webuniversalbackup/internal/domain"
)

func (s *Store) CreateUser(ctx context.Context, email, passwordHash string, isAdmin bool) (domain.User, error) {
	u := domain.User{ID: NewID(), Email: email, PasswordHash: passwordHash, IsAdmin: isAdmin, CreatedAt: time.Now().UTC()}
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO users (id, email, password_hash, is_admin, created_at) VALUES (?, ?, ?, ?, ?)`,
		u.ID, u.Email, u.PasswordHash, u.IsAdmin, formatTime(u.CreatedAt))
	if isUniqueViolation(err) {
		return domain.User{}, ErrConflict
	}
	return u, err
}

const userColumns = `id, email, password_hash, is_admin, created_at, disabled_at,
	EXISTS (SELECT 1 FROM user_totp t WHERE t.user_id = users.id AND t.enabled_at IS NOT NULL)`

func scanUser(row interface{ Scan(...any) error }) (domain.User, error) {
	var u domain.User
	var created string
	var disabled sql.NullString
	if err := row.Scan(&u.ID, &u.Email, &u.PasswordHash, &u.IsAdmin, &created, &disabled, &u.TOTPEnabled); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return domain.User{}, ErrNotFound
		}
		return domain.User{}, err
	}
	u.CreatedAt, u.DisabledAt = parseTime(created), parseNullTime(disabled)
	return u, nil
}

// SetPassword replaces a user's password hash.
// ApplyUserChange applies every part of ch or none. It refuses (domain.ErrLastAdmin)
// a change or deletion that would leave the server without an active administrator,
// checked inside the transaction so two concurrent changes cannot both pass.
func (s *Store) ApplyUserChange(ctx context.Context, userID string, ch domain.UserChange) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		before, err := activeAdmins(ctx, tx)
		if err != nil {
			return err
		}
		if ch.IsAdmin != nil {
			if err := expectOne(tx.ExecContext(ctx, `UPDATE users SET is_admin = ? WHERE id = ?`, *ch.IsAdmin, userID)); err != nil {
				return err
			}
		}
		if ch.Disabled != nil {
			q, args := `UPDATE users SET disabled_at = NULL WHERE id = ?`, []any{userID}
			if *ch.Disabled {
				q, args = `UPDATE users SET disabled_at = COALESCE(disabled_at, ?) WHERE id = ?`, []any{now(), userID}
			}
			if err := expectOne(tx.ExecContext(ctx, q, args...)); err != nil {
				return err
			}
		}
		if ch.PasswordHash != "" {
			if err := expectOne(tx.ExecContext(ctx, `UPDATE users SET password_hash = ? WHERE id = ?`, ch.PasswordHash, userID)); err != nil {
				return err
			}
		}
		if ch.ResetTOTP {
			for _, q := range []string{`DELETE FROM user_totp WHERE user_id = ?`, `DELETE FROM recovery_codes WHERE user_id = ?`} {
				if _, err := tx.ExecContext(ctx, q, userID); err != nil {
					return err
				}
			}
		}
		if ch.EndSessions {
			if _, err := tx.ExecContext(ctx, `DELETE FROM credentials WHERE user_id = ? AND kind = ? AND id != ?`,
				userID, domain.CredentialSession, ch.KeepSession); err != nil {
				return err
			}
		}
		return keepsAnAdmin(ctx, tx, before)
	})
}

// DeleteUser removes a user; credentials and jobs go with it (ON DELETE CASCADE).
func (s *Store) DeleteUser(ctx context.Context, userID string) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		before, err := activeAdmins(ctx, tx)
		if err != nil {
			return err
		}
		if err := expectOne(tx.ExecContext(ctx, `DELETE FROM users WHERE id = ?`, userID)); err != nil {
			return err
		}
		return keepsAnAdmin(ctx, tx, before)
	})
}

func activeAdmins(ctx context.Context, tx *sql.Tx) (int, error) {
	var n int
	err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM users WHERE is_admin = 1 AND disabled_at IS NULL`).Scan(&n)
	return n, err
}

// keepsAnAdmin refuses a change that took the last active administrator away.
// Changes that do not remove one (a password, a server still being set up) pass.
func keepsAnAdmin(ctx context.Context, tx *sql.Tx, before int) error {
	after, err := activeAdmins(ctx, tx)
	if err != nil {
		return err
	}
	if before > 0 && after == 0 {
		return domain.ErrLastAdmin
	}
	return nil
}

// inTx runs fn in a transaction, committed only if fn returns nil.
func (s *Store) inTx(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

func expectOne(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) UserByEmail(ctx context.Context, email string) (domain.User, error) {
	return scanUser(s.db.QueryRowContext(ctx, `SELECT `+userColumns+` FROM users WHERE email = ?`, email))
}

func (s *Store) UserByID(ctx context.Context, id string) (domain.User, error) {
	return scanUser(s.db.QueryRowContext(ctx, `SELECT `+userColumns+` FROM users WHERE id = ?`, id))
}

func (s *Store) ListUsers(ctx context.Context) ([]domain.User, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+userColumns+` FROM users ORDER BY created_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.User
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// CreateFirstAdmin creates an administrator only if there are no users at all, in
// one statement, so two concurrent setups cannot both succeed. ErrConflict otherwise.
func (s *Store) CreateFirstAdmin(ctx context.Context, email, passwordHash string) (domain.User, error) {
	u := domain.User{ID: NewID(), Email: email, PasswordHash: passwordHash, IsAdmin: true, CreatedAt: time.Now().UTC()}
	res, err := s.db.ExecContext(ctx, `
		INSERT INTO users (id, email, password_hash, is_admin, created_at)
		SELECT ?, ?, ?, 1, ? WHERE NOT EXISTS (SELECT 1 FROM users)`,
		u.ID, u.Email, u.PasswordHash, formatTime(u.CreatedAt))
	if err != nil {
		return domain.User{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return domain.User{}, ErrConflict
	}
	return u, nil
}

func (s *Store) CountUsers(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM users`).Scan(&n)
	return n, err
}

func hashSecret(secret string) []byte {
	h := sha256.Sum256([]byte(secret))
	return h[:]
}

func (s *Store) CreateCredential(ctx context.Context, userID, kind, name, secret string, expiresAt *time.Time) (domain.Credential, error) {
	c := domain.Credential{ID: NewID(), UserID: userID, Kind: kind, Name: name, CreatedAt: time.Now().UTC(), ExpiresAt: expiresAt}
	var exp any
	if expiresAt != nil {
		exp = formatTime(*expiresAt)
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO credentials (id, user_id, kind, name, secret_hash, created_at, expires_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		c.ID, c.UserID, c.Kind, c.Name, hashSecret(secret), formatTime(c.CreatedAt), exp)
	return c, err
}

// Authenticate resolves a bearer secret to its credential and user. Expired credentials are not found.
func (s *Store) Authenticate(ctx context.Context, secret string) (domain.Credential, domain.User, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT c.id, c.user_id, c.kind, c.name, c.created_at, c.expires_at, c.last_used_at,
		       u.id, u.email, u.password_hash, u.is_admin, u.created_at,
		       EXISTS (SELECT 1 FROM user_totp t WHERE t.user_id = u.id AND t.enabled_at IS NOT NULL)
		FROM credentials c JOIN users u ON u.id = c.user_id
		WHERE c.secret_hash = ? AND u.disabled_at IS NULL`, hashSecret(secret))
	var c domain.Credential
	var u domain.User
	var cCreated, uCreated string
	var cExp, cUsed sql.NullString
	err := row.Scan(&c.ID, &c.UserID, &c.Kind, &c.Name, &cCreated, &cExp, &cUsed,
		&u.ID, &u.Email, &u.PasswordHash, &u.IsAdmin, &uCreated, &u.TOTPEnabled)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Credential{}, domain.User{}, ErrNotFound
	}
	if err != nil {
		return domain.Credential{}, domain.User{}, err
	}
	c.CreatedAt, u.CreatedAt = parseTime(cCreated), parseTime(uCreated)
	c.ExpiresAt, c.LastUsedAt = parseNullTime(cExp), parseNullTime(cUsed)
	if c.Expired(time.Now()) {
		return domain.Credential{}, domain.User{}, ErrNotFound
	}
	// Record use at most once a minute to keep writes rare.
	if c.LastUsedAt == nil || time.Since(*c.LastUsedAt) > time.Minute {
		_, _ = s.db.ExecContext(ctx, `UPDATE credentials SET last_used_at = ? WHERE id = ?`, now(), c.ID)
	}
	return c, u, nil
}

func (s *Store) ListCredentials(ctx context.Context, userID, kind string) ([]domain.Credential, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, user_id, kind, name, created_at, expires_at, last_used_at
		FROM credentials WHERE user_id = ? AND kind = ? ORDER BY created_at`, userID, kind)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.Credential
	for rows.Next() {
		var c domain.Credential
		var created string
		var exp, used sql.NullString
		if err := rows.Scan(&c.ID, &c.UserID, &c.Kind, &c.Name, &created, &exp, &used); err != nil {
			return nil, err
		}
		c.CreatedAt, c.ExpiresAt, c.LastUsedAt = parseTime(created), parseNullTime(exp), parseNullTime(used)
		out = append(out, c)
	}
	return out, rows.Err()
}

// DeleteCredential removes a credential of the given kind owned by userID.
func (s *Store) DeleteCredential(ctx context.Context, userID, kind, id string) error {
	return expectOne(s.db.ExecContext(ctx,
		`DELETE FROM credentials WHERE id = ? AND user_id = ? AND kind = ?`, id, userID, kind))
}

// DeleteSessions ends a user's browser sessions, except keepID (which may be empty).
// API tokens are not touched.
func (s *Store) DeleteSessions(ctx context.Context, userID, keepID string) error {
	_, err := s.db.ExecContext(ctx,
		`DELETE FROM credentials WHERE user_id = ? AND kind = ? AND id != ?`, userID, domain.CredentialSession, keepID)
	return err
}

func (s *Store) DeleteExpiredCredentials(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM credentials WHERE expires_at IS NOT NULL AND expires_at < ?`, now())
	return err
}
