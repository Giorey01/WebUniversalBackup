package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/giorey01/webuniversalbackup/internal/domain"
)

const cloudColumns = `id, user_id, name, provider, status, created_at, last_backup_at, folder`

func scanCloud(row interface{ Scan(...any) error }) (domain.CloudAccount, error) {
	var a domain.CloudAccount
	var created string
	var last sql.NullString
	err := row.Scan(&a.ID, &a.UserID, &a.Name, &a.Provider, &a.Status, &created, &last, &a.Folder)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.CloudAccount{}, ErrNotFound
	}
	if err != nil {
		return domain.CloudAccount{}, err
	}
	a.CreatedAt = parseTime(created)
	if last.Valid {
		t := parseTime(last.String)
		a.LastBackupAt = &t
	}
	return a, nil
}

// CreateCloudAccount adds an account being connected. ErrConflict: the name is taken.
func (s *Store) CreateCloudAccount(ctx context.Context, a domain.CloudAccount) (domain.CloudAccount, error) {
	a.ID = NewID()
	_, err := s.db.ExecContext(ctx, `INSERT INTO cloud_accounts (id, user_id, name, provider, status, folder, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)`, a.ID, a.UserID, a.Name, a.Provider, domain.CloudConnecting, a.Folder, now())
	if isUniqueViolation(err) {
		return domain.CloudAccount{}, ErrConflict
	}
	if err != nil {
		return domain.CloudAccount{}, err
	}
	return s.GetCloudAccount(ctx, a.UserID, a.ID)
}

func (s *Store) GetCloudAccount(ctx context.Context, userID, id string) (domain.CloudAccount, error) {
	return scanCloud(s.db.QueryRowContext(ctx, `SELECT `+cloudColumns+` FROM cloud_accounts WHERE user_id = ? AND id = ?`, userID, id))
}

func (s *Store) ListCloudAccounts(ctx context.Context, userID string) ([]domain.CloudAccount, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+cloudColumns+` FROM cloud_accounts WHERE user_id = ? ORDER BY name`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.CloudAccount{}
	for rows.Next() {
		a, err := scanCloud(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// CloudConfig returns the sealed rclone config and the pending question's state.
func (s *Store) CloudConfig(ctx context.Context, userID, id string) (sealed []byte, state string, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT config_sealed, state FROM cloud_accounts WHERE user_id = ? AND id = ?`,
		userID, id).Scan(&sealed, &state)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, "", ErrNotFound
	}
	return sealed, state, err
}

// SaveCloudConfig stores the sealed config, the pending state and the status.
func (s *Store) SaveCloudConfig(ctx context.Context, userID, id string, sealed []byte, state, status string) error {
	return expectOne(s.db.ExecContext(ctx, `UPDATE cloud_accounts SET config_sealed = ?, state = ?, status = ?
		WHERE user_id = ? AND id = ?`, sealed, state, status, userID, id))
}

// SetCloudFolder sets the folder of the account to copy.
func (s *Store) SetCloudFolder(ctx context.Context, userID, id, folder string) error {
	return expectOne(s.db.ExecContext(ctx, `UPDATE cloud_accounts SET folder = ? WHERE user_id = ? AND id = ?`, folder, userID, id))
}

// TouchCloudBackup records the end of a backup of the account.
func (s *Store) TouchCloudBackup(ctx context.Context, userID, id string, at time.Time) error {
	return expectOne(s.db.ExecContext(ctx, `UPDATE cloud_accounts SET last_backup_at = ? WHERE user_id = ? AND id = ?`,
		at.UTC().Format(timeFormat), userID, id))
}

func (s *Store) DeleteCloudAccount(ctx context.Context, userID, id string) error {
	return expectOne(s.db.ExecContext(ctx, `DELETE FROM cloud_accounts WHERE user_id = ? AND id = ?`, userID, id))
}
