package store

import (
	"context"
	"database/sql"
	"errors"

	"github.com/giorey01/webuniversalbackup/internal/domain"
)

const deviceColumns = `id, user_id, name, platform, model, os_version, created_at, last_seen_at`

func scanDevice(row interface{ Scan(...any) error }) (domain.Device, error) {
	var d domain.Device
	var created string
	var seen sql.NullString
	err := row.Scan(&d.ID, &d.UserID, &d.Name, &d.Platform, &d.Model, &d.OSVersion, &created, &seen)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Device{}, ErrNotFound
	}
	if err != nil {
		return domain.Device{}, err
	}
	d.CreatedAt = parseTime(created)
	if seen.Valid {
		t := parseTime(seen.String)
		d.LastSeenAt = &t
	}
	return d, nil
}

// TouchDevice records that the user's device with this name was just used,
// creating it on first use, and returns it.
func (s *Store) TouchDevice(ctx context.Context, userID, name string) (domain.Device, error) {
	ts := now()
	if _, err := s.db.ExecContext(ctx, `
		INSERT INTO devices (id, user_id, name, created_at, last_seen_at) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT (user_id, name) DO UPDATE SET last_seen_at = excluded.last_seen_at`,
		NewID(), userID, name, ts, ts); err != nil {
		return domain.Device{}, err
	}
	return scanDevice(s.db.QueryRowContext(ctx,
		`SELECT `+deviceColumns+` FROM devices WHERE user_id = ? AND name = ?`, userID, name))
}

func (s *Store) ListDevices(ctx context.Context, userID string) ([]domain.Device, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+deviceColumns+` FROM devices WHERE user_id = ? ORDER BY name`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.Device{}
	for rows.Next() {
		d, err := scanDevice(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func (s *Store) GetDevice(ctx context.Context, userID, id string) (domain.Device, error) {
	return scanDevice(s.db.QueryRowContext(ctx,
		`SELECT `+deviceColumns+` FROM devices WHERE user_id = ? AND id = ?`, userID, id))
}

// UpdateDeviceInfo sets what is known about the device's hardware and system.
func (s *Store) UpdateDeviceInfo(ctx context.Context, userID, id, platform, model, osVersion string) error {
	return expectOne(s.db.ExecContext(ctx, `UPDATE devices SET platform = ?, model = ?, os_version = ?
		WHERE user_id = ? AND id = ?`, platform, model, osVersion, userID, id))
}
