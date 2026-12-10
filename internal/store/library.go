package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/giorey01/webuniversalbackup/internal/domain"
)

const libraryColumns = `user_id, device, path, size, mtime, sha256, created_at, updated_at, versions, taken_at`

func scanLibraryFile(row interface{ Scan(...any) error }) (domain.LibraryFile, error) {
	var f domain.LibraryFile
	var mtime, created, updated string
	var taken sql.NullString
	err := row.Scan(&f.UserID, &f.Device, &f.Path, &f.Size, &mtime, &f.SHA256, &created, &updated, &f.Versions, &taken)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.LibraryFile{}, ErrNotFound
	}
	if err != nil {
		return domain.LibraryFile{}, err
	}
	f.ModTime, f.CreatedAt, f.UpdatedAt = parseTime(mtime), parseTime(created), parseTime(updated)
	f.TakenRead = taken.Valid
	if taken.Valid && taken.String != "" {
		f.TakenAt = parseTime(taken.String)
	}
	return f, nil
}

// LibraryFiles returns the user's library files of a device among paths, keyed by path.
func (s *Store) LibraryFiles(ctx context.Context, userID, device string, paths []string) (map[string]domain.LibraryFile, error) {
	out := make(map[string]domain.LibraryFile, len(paths))
	const batch = 500 // stay well under SQLite's limit on bound parameters
	for start := 0; start < len(paths); start += batch {
		part := paths[start:min(start+batch, len(paths))]
		args := []any{userID, device}
		for _, p := range part {
			args = append(args, p)
		}
		rows, err := s.db.QueryContext(ctx, `SELECT `+libraryColumns+` FROM library_files
			WHERE user_id = ? AND device = ? AND path IN (?`+strings.Repeat(`, ?`, len(part)-1)+`)`, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			f, err := scanLibraryFile(rows)
			if err != nil {
				rows.Close()
				return nil, err
			}
			out[f.Path] = f
		}
		if err := rows.Close(); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// AllLibraryFiles lists every file of a user's device, sorted by path.
func (s *Store) AllLibraryFiles(ctx context.Context, userID, device string) ([]domain.LibraryFile, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+libraryColumns+` FROM library_files
		WHERE user_id = ? AND device = ? ORDER BY path`, userID, device)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.LibraryFile
	for rows.Next() {
		f, err := scanLibraryFile(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// SaveLibraryFile records a file stored in the library and clears its pending
// import, in one transaction. When old is not nil, the previous copy was kept at
// old.StoredPath and is recorded as a version.
func (s *Store) SaveLibraryFile(ctx context.Context, f domain.LibraryFile, old *domain.LibraryVersion) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	ts := now()
	bump := 0
	if old != nil {
		bump = 1
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO library_versions (user_id, device, path, stored_path, size, mtime, sha256, archived_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
			old.UserID, old.Device, old.Path, old.StoredPath, old.Size, formatTime(old.ModTime), old.SHA256, ts); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO library_files (user_id, device, path, size, mtime, sha256, created_at, updated_at, versions)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (user_id, device, path) DO UPDATE SET
			size = excluded.size, mtime = excluded.mtime, sha256 = excluded.sha256,
			updated_at = excluded.updated_at, versions = library_files.versions + ?,
			taken_at = CASE WHEN library_files.sha256 = excluded.sha256 THEN library_files.taken_at END`,
		f.UserID, f.Device, f.Path, f.Size, formatTime(f.ModTime), f.SHA256, ts, ts, bump, bump); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM library_pending WHERE user_id = ? AND device = ? AND path = ?`,
		f.UserID, f.Device, f.Path); err != nil {
		return err
	}
	return tx.Commit()
}

// BeginLibraryImport records an import about to move files. It replaces a stale
// record for the same file, which the caller must have resolved first.
func (s *Store) BeginLibraryImport(ctx context.Context, op domain.LibraryPending) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT OR REPLACE INTO library_pending (user_id, device, path, size, mtime, sha256, temp_path,
			version_path, old_size, old_mtime, old_sha256, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		op.UserID, op.Device, op.Path, op.Size, formatTime(op.ModTime), op.SHA256, op.TempPath,
		op.VersionPath, op.OldSize, formatTimeOrEmpty(op.OldModTime), op.OldSHA256, now())
	return err
}

// PendingLibraryImports lists unfinished imports of a device, or of every device
// of every user when userID is empty.
func (s *Store) PendingLibraryImports(ctx context.Context, userID, device string) ([]domain.LibraryPending, error) {
	q := `SELECT user_id, device, path, size, mtime, sha256, temp_path, version_path, old_size, old_mtime, old_sha256
		FROM library_pending`
	var args []any
	if userID != "" {
		q += ` WHERE user_id = ? AND device = ?`
		args = append(args, userID, device)
	}
	rows, err := s.db.QueryContext(ctx, q+` ORDER BY user_id, device, path`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.LibraryPending
	for rows.Next() {
		var op domain.LibraryPending
		var mtime, oldMtime string
		if err := rows.Scan(&op.UserID, &op.Device, &op.Path, &op.Size, &mtime, &op.SHA256, &op.TempPath,
			&op.VersionPath, &op.OldSize, &oldMtime, &op.OldSHA256); err != nil {
			return nil, err
		}
		op.ModTime = parseTime(mtime)
		if oldMtime != "" {
			op.OldModTime = parseTime(oldMtime)
		}
		out = append(out, op)
	}
	return out, rows.Err()
}

// DropLibraryImport forgets an import that was undone.
func (s *Store) DropLibraryImport(ctx context.Context, userID, device, path string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM library_pending WHERE user_id = ? AND device = ? AND path = ?`,
		userID, device, path)
	return err
}

func formatTimeOrEmpty(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return formatTime(t)
}

// SetLibraryTakenAt records when a file was taken (zero: the file has no date),
// unless its content changed since it was read.
func (s *Store) SetLibraryTakenAt(ctx context.Context, userID, device, path, sha string, taken time.Time) error {
	_, err := s.db.ExecContext(ctx, `UPDATE library_files SET taken_at = ?
		WHERE user_id = ? AND device = ? AND path = ? AND sha256 = ?`,
		formatTimeOrEmpty(taken), userID, device, path, sha)
	return err
}

// LibraryDevices summarizes the user's device folders.
func (s *Store) LibraryDevices(ctx context.Context, userID string) ([]domain.LibraryDevice, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT device, COUNT(*), COALESCE(SUM(size), 0), MAX(updated_at)
		FROM library_files WHERE user_id = ? GROUP BY device ORDER BY device`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.LibraryDevice{}
	for rows.Next() {
		var d domain.LibraryDevice
		var updated string
		if err := rows.Scan(&d.Name, &d.Files, &d.Bytes, &updated); err != nil {
			return nil, err
		}
		d.UpdatedAt = parseTime(updated)
		out = append(out, d)
	}
	return out, rows.Err()
}

// LibraryVersions lists the kept older copies of one file, newest first.
func (s *Store) LibraryVersions(ctx context.Context, userID, device, path string) ([]domain.LibraryVersion, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT user_id, device, path, stored_path, size, mtime, sha256, archived_at
		FROM library_versions WHERE user_id = ? AND device = ? AND path = ? ORDER BY archived_at DESC`,
		userID, device, path)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.LibraryVersion
	for rows.Next() {
		var v domain.LibraryVersion
		var mtime, archived string
		if err := rows.Scan(&v.UserID, &v.Device, &v.Path, &v.StoredPath, &v.Size, &mtime, &v.SHA256, &archived); err != nil {
			return nil, err
		}
		v.ModTime, v.ArchivedAt = parseTime(mtime), parseTime(archived)
		out = append(out, v)
	}
	return out, rows.Err()
}

// DeleteLibraryFiles forgets files of a user's device, with their older versions.
func (s *Store) DeleteLibraryFiles(ctx context.Context, userID, device string, paths []string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	const batch = 500
	for start := 0; start < len(paths); start += batch {
		part := paths[start:min(start+batch, len(paths))]
		args := []any{userID, device}
		for _, p := range part {
			args = append(args, p)
		}
		in := `(?` + strings.Repeat(`, ?`, len(part)-1) + `)`
		for _, table := range []string{"library_files", "library_versions"} {
			if _, err := tx.ExecContext(ctx, `DELETE FROM `+table+` WHERE user_id = ? AND device = ? AND path IN `+in, args...); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}

// DeleteLibraryDevice forgets every file of a user's device, with versions and pending imports.
func (s *Store) DeleteLibraryDevice(ctx context.Context, userID, device string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, table := range []string{"library_files", "library_versions", "library_pending"} {
		if _, err := tx.ExecContext(ctx, `DELETE FROM `+table+` WHERE user_id = ? AND device = ?`, userID, device); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// AllLibraryVersions lists the kept older copies of every file of a user's device.
func (s *Store) AllLibraryVersions(ctx context.Context, userID, device string) ([]domain.LibraryVersion, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT user_id, device, path, stored_path, size, mtime, sha256, archived_at
		FROM library_versions WHERE user_id = ? AND device = ?`, userID, device)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.LibraryVersion
	for rows.Next() {
		var v domain.LibraryVersion
		var mtime, archived string
		if err := rows.Scan(&v.UserID, &v.Device, &v.Path, &v.StoredPath, &v.Size, &mtime, &v.SHA256, &archived); err != nil {
			return nil, err
		}
		v.ModTime, v.ArchivedAt = parseTime(mtime), parseTime(archived)
		out = append(out, v)
	}
	return out, rows.Err()
}
