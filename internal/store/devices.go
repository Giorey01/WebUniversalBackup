package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/giorey01/webuniversalbackup/internal/domain"
)

const deviceColumns = `id, user_id, name, platform, model, os_version, created_at, last_seen_at, serial, backup_prefs`

func scanDevice(row interface{ Scan(...any) error }) (domain.Device, error) {
	var d domain.Device
	var created string
	var seen, serial, prefs sql.NullString
	err := row.Scan(&d.ID, &d.UserID, &d.Name, &d.Platform, &d.Model, &d.OSVersion, &created, &seen, &serial, &prefs)
	d.Serial = serial.String
	if prefs.Valid {
		var p domain.BackupPrefs
		if json.Unmarshal([]byte(prefs.String), &p) == nil {
			d.BackupPrefs = &p
		}
	}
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

// SetDeviceBackupPrefs records the choices of the device's last phone backup.
func (s *Store) SetDeviceBackupPrefs(ctx context.Context, userID, id string, p domain.BackupPrefs) error {
	raw, err := json.Marshal(p)
	if err != nil {
		return err
	}
	return expectOne(s.db.ExecContext(ctx, `UPDATE devices SET backup_prefs = ? WHERE user_id = ? AND id = ?`,
		string(raw), userID, id))
}

// DeviceBySerial finds the user's device tied to a hardware id.
func (s *Store) DeviceBySerial(ctx context.Context, userID, serial string) (domain.Device, error) {
	return scanDevice(s.db.QueryRowContext(ctx,
		`SELECT `+deviceColumns+` FROM devices WHERE user_id = ? AND serial = ?`, userID, serial))
}

// CreateDetectedDevice adds a device for a newly detected phone. When the name is
// taken it tries "name (2)", "name (3)" and so on.
func (s *Store) CreateDetectedDevice(ctx context.Context, userID, name, serial, platform, model, osVersion string) (domain.Device, error) {
	ts := now()
	for i := 1; i <= 50; i++ {
		n := name
		if i > 1 {
			n = fmt.Sprintf("%s (%d)", name, i)
		}
		_, err := s.db.ExecContext(ctx, `INSERT INTO devices (id, user_id, name, platform, model, os_version, created_at, last_seen_at, serial)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`, NewID(), userID, n, platform, model, osVersion, ts, ts, serial)
		if isUniqueViolation(err) {
			if d, err := s.DeviceBySerial(ctx, userID, serial); err == nil {
				return d, nil // another request created it first
			}
			continue
		}
		if err != nil {
			return domain.Device{}, err
		}
		return s.DeviceBySerial(ctx, userID, serial)
	}
	return domain.Device{}, ErrConflict
}

// LinkDeviceSerial ties an existing device, not yet tied to any phone, to a hardware id.
func (s *Store) LinkDeviceSerial(ctx context.Context, userID, id, serial string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE devices SET serial = ? WHERE user_id = ? AND id = ? AND serial IS NULL`, serial, userID, id)
	if isUniqueViolation(err) {
		return ErrConflict
	}
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// UpdateDetectedDevice records what a detector read and when it saw the phone.
// Empty values keep what the device has.
func (s *Store) UpdateDetectedDevice(ctx context.Context, userID, id, platform, model, osVersion string) error {
	return expectOne(s.db.ExecContext(ctx, `UPDATE devices SET
		platform = CASE WHEN ? = '' THEN platform ELSE ? END,
		model = CASE WHEN ? = '' THEN model ELSE ? END,
		os_version = CASE WHEN ? = '' THEN os_version ELSE ? END,
		last_seen_at = ?
		WHERE user_id = ? AND id = ?`, platform, platform, model, model, osVersion, osVersion, now(), userID, id))
}

// AddPairedPhone records that a user paired an Android phone with the server.
func (s *Store) AddPairedPhone(ctx context.Context, serial, userID string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO paired_phones (serial, user_id, paired_at) VALUES (?, ?, ?)
		ON CONFLICT (serial, user_id) DO UPDATE SET paired_at = excluded.paired_at`, serial, userID, now())
	return err
}

// RemovePairedPhone forgets a pairing of the user.
func (s *Store) RemovePairedPhone(ctx context.Context, serial, userID string) error {
	return expectOne(s.db.ExecContext(ctx, `DELETE FROM paired_phones WHERE serial = ? AND user_id = ?`, serial, userID))
}

// PairedPhones maps each paired serial to the users who paired it.
func (s *Store) PairedPhones(ctx context.Context) (map[string][]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT serial, user_id FROM paired_phones ORDER BY paired_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]string{}
	for rows.Next() {
		var serial, user string
		if err := rows.Scan(&serial, &user); err != nil {
			return nil, err
		}
		out[serial] = append(out[serial], user)
	}
	return out, rows.Err()
}

// DeleteDevice removes a user's device from the list. Its backups are not touched.
func (s *Store) DeleteDevice(ctx context.Context, userID, id string) error {
	return expectOne(s.db.ExecContext(ctx, `DELETE FROM devices WHERE user_id = ? AND id = ?`, userID, id))
}
