package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/giorey01/webuniversalbackup/internal/domain"
)

// --- settings ---

func (s *Store) GetSetting(ctx context.Context, key string) ([]byte, error) {
	var v []byte
	err := s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return v, err
}

func (s *Store) SetSetting(ctx context.Context, key string, value []byte) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO settings (key, value) VALUES (?, ?) ON CONFLICT (key) DO UPDATE SET value = excluded.value`, key, value)
	return err
}

// --- repositories ---

func (s *Store) GetRepository(ctx context.Context, userID string) (domain.Repository, error) {
	var r domain.Repository
	var created string
	var initialized sql.NullString
	err := s.db.QueryRowContext(ctx, `
		SELECT user_id, password_sealed, created_at, initialized_at, size_bytes
		FROM repositories WHERE user_id = ?`, userID).
		Scan(&r.UserID, &r.PasswordSealed, &created, &initialized, &r.SizeBytes)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Repository{}, ErrNotFound
	}
	if err != nil {
		return domain.Repository{}, err
	}
	r.CreatedAt, r.InitializedAt = parseTime(created), parseNullTime(initialized)
	return r, nil
}

// CreateRepository records a new repository; ErrConflict if the user has one.
func (s *Store) CreateRepository(ctx context.Context, userID string, passwordSealed []byte) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO repositories (user_id, password_sealed, created_at) VALUES (?, ?, ?)`,
		userID, passwordSealed, now())
	if isUniqueViolation(err) { // SQLite reports text primary keys as UNIQUE violations
		return ErrConflict
	}
	return err
}

func (s *Store) MarkRepositoryInitialized(ctx context.Context, userID string) error {
	return expectOne(s.db.ExecContext(ctx,
		`UPDATE repositories SET initialized_at = COALESCE(initialized_at, ?) WHERE user_id = ?`, now(), userID))
}

func (s *Store) SetRepositorySize(ctx context.Context, userID string, size int64) error {
	return expectOne(s.db.ExecContext(ctx, `UPDATE repositories SET size_bytes = ? WHERE user_id = ?`, size, userID))
}

// --- uploads ---

const uploadColumns = `id, user_id, status, device_name, mode, job_id, created_at, expires_at`

func scanUpload(row interface{ Scan(...any) error }) (domain.Upload, error) {
	var u domain.Upload
	var job sql.NullString
	var created, expires string
	err := row.Scan(&u.ID, &u.UserID, &u.Status, &u.DeviceName, &u.Mode, &job, &created, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Upload{}, ErrNotFound
	}
	if err != nil {
		return domain.Upload{}, err
	}
	u.JobID, u.CreatedAt, u.ExpiresAt = job.String, parseTime(created), parseTime(expires)
	return u, nil
}

func (s *Store) CreateUpload(ctx context.Context, userID, deviceName, mode string, expiresAt time.Time) (domain.Upload, error) {
	u := domain.Upload{ID: NewID(), UserID: userID, Status: domain.UploadOpen, DeviceName: deviceName, Mode: mode,
		CreatedAt: time.Now().UTC(), ExpiresAt: expiresAt.UTC()}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO uploads (id, user_id, status, device_name, mode, created_at, expires_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		u.ID, u.UserID, u.Status, u.DeviceName, u.Mode, formatTime(u.CreatedAt), formatTime(u.ExpiresAt))
	return u, err
}

// GetUpload returns the upload only if it belongs to userID.
func (s *Store) GetUpload(ctx context.Context, userID, id string) (domain.Upload, error) {
	return scanUpload(s.db.QueryRowContext(ctx,
		`SELECT `+uploadColumns+` FROM uploads WHERE id = ? AND user_id = ?`, id, userID))
}

// ListUploads returns a user's uploads, newest first.
func (s *Store) ListUploads(ctx context.Context, userID string, limit int) ([]domain.Upload, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+uploadColumns+` FROM uploads WHERE user_id = ? ORDER BY created_at DESC, id DESC LIMIT ?`, userID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.Upload{}
	for rows.Next() {
		u, err := scanUpload(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// SetUploadStatus moves a user's upload from one status to another; ErrNotFound if
// it is not in status from. jobID is stored when not empty, cleared when reopening.
func (s *Store) SetUploadStatus(ctx context.Context, userID, id, from, to, jobID string) error {
	return expectOne(s.db.ExecContext(ctx, `
		UPDATE uploads SET status = ?,
			job_id = CASE WHEN ? = 'open' THEN NULL WHEN ? != '' THEN ? ELSE job_id END
		WHERE id = ? AND user_id = ? AND status = ?`,
		to, to, jobID, jobID, id, userID, from))
}

// ExpiredUploads lists open uploads past their expiry time.
func (s *Store) ExpiredUploads(ctx context.Context, now time.Time) ([]domain.Upload, error) {
	return s.queryUploads(ctx, `SELECT `+uploadColumns+` FROM uploads WHERE status = ? AND expires_at < ?`,
		domain.UploadOpen, formatTime(now))
}

// StalledUploads lists committed uploads whose backup job ended without success,
// for example because the server restarted during it.
func (s *Store) StalledUploads(ctx context.Context) ([]domain.Upload, error) {
	return s.queryUploads(ctx, `
		SELECT u.id, u.user_id, u.status, u.device_name, u.mode, u.job_id, u.created_at, u.expires_at
		FROM uploads u JOIN jobs j ON j.id = u.job_id
		WHERE u.status = ? AND j.status IN (?, ?, ?)`,
		domain.UploadCommitted, domain.JobFailed, domain.JobCanceled, domain.JobInterrupted)
}

// FinishedUploads lists uploads still committed although their job succeeded:
// the job stored them but could not mark them done.
func (s *Store) FinishedUploads(ctx context.Context) ([]domain.Upload, error) {
	return s.queryUploads(ctx, `
		SELECT u.id, u.user_id, u.status, u.device_name, u.mode, u.job_id, u.created_at, u.expires_at
		FROM uploads u JOIN jobs j ON j.id = u.job_id
		WHERE u.status = ? AND j.status IN (?, ?)`,
		domain.UploadCommitted, domain.JobSucceeded, domain.JobSucceededWithExclusions)
}

func (s *Store) queryUploads(ctx context.Context, q string, args ...any) ([]domain.Upload, error) {
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.Upload
	for rows.Next() {
		u, err := scanUpload(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// --- upload files ---

const fileColumns = `id, upload_id, path, size, received, modified_at, status, reject_reason`

func scanFile(row interface{ Scan(...any) error }) (domain.UploadFile, error) {
	var f domain.UploadFile
	var mod, reason sql.NullString
	err := row.Scan(&f.ID, &f.UploadID, &f.Path, &f.Size, &f.Received, &mod, &f.Status, &reason)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.UploadFile{}, ErrNotFound
	}
	if err != nil {
		return domain.UploadFile{}, err
	}
	f.ModifiedAt, f.RejectReason = parseNullTime(mod), reason.String
	return f, nil
}

// AddUploadFile records a declared file; ErrConflict if the path is already declared.
func (s *Store) AddUploadFile(ctx context.Context, f domain.UploadFile) (domain.UploadFile, error) {
	f.ID = NewID()
	var mod any
	if f.ModifiedAt != nil {
		mod = formatTime(*f.ModifiedAt)
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO upload_files (id, upload_id, path, size, received, modified_at, status, reject_reason)
		VALUES (?, ?, ?, ?, 0, ?, ?, ?)`,
		f.ID, f.UploadID, f.Path, f.Size, mod, f.Status, nullString(f.RejectReason))
	if isUniqueViolation(err) {
		return domain.UploadFile{}, ErrConflict
	}
	return f, err
}

// GetUploadFile and ListUploadFiles take an upload id that the caller has already
// checked belongs to the user (GetUpload filters by user id).
func (s *Store) GetUploadFile(ctx context.Context, uploadID, fileID string) (domain.UploadFile, error) {
	return scanFile(s.db.QueryRowContext(ctx,
		`SELECT `+fileColumns+` FROM upload_files WHERE id = ? AND upload_id = ?`, fileID, uploadID))
}

func (s *Store) ListUploadFiles(ctx context.Context, uploadID string) ([]domain.UploadFile, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+fileColumns+` FROM upload_files WHERE upload_id = ? ORDER BY path`, uploadID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.UploadFile{}
	for rows.Next() {
		f, err := scanFile(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// SetFileReceived records how many bytes of a pending file are stored.
func (s *Store) SetFileReceived(ctx context.Context, fileID string, received int64, complete bool) error {
	status := domain.FilePending
	if complete {
		status = domain.FileComplete
	}
	return expectOne(s.db.ExecContext(ctx,
		`UPDATE upload_files SET received = ?, status = ? WHERE id = ? AND status = ?`,
		received, status, fileID, domain.FilePending))
}

// StagedBytes is the declared size of the accepted files in a user's open or
// committed uploads: disk space the server has promised but not yet released.
func (s *Store) StagedBytes(ctx context.Context, userID string) (int64, error) {
	var n int64
	err := s.db.QueryRowContext(ctx, `
		SELECT COALESCE(SUM(f.size), 0) FROM upload_files f JOIN uploads u ON u.id = f.upload_id
		WHERE u.user_id = ? AND u.status IN (?, ?) AND f.status != ?`,
		userID, domain.UploadOpen, domain.UploadCommitted, domain.FileRejected).Scan(&n)
	return n, err
}

// PathConflicts reports whether path clashes with a file already declared in the
// upload: the same path, a declared file where path needs a directory (one of
// ancestors), or declared files inside path.
func (s *Store) PathConflicts(ctx context.Context, uploadID, path string, ancestors []string) (bool, error) {
	q := `SELECT EXISTS (SELECT 1 FROM upload_files WHERE upload_id = ? AND (path = ? OR substr(path, 1, ?) = ?`
	args := []any{uploadID, path, len(path) + 1, path + "/"}
	if len(ancestors) > 0 {
		q += ` OR path IN (?` + strings.Repeat(`, ?`, len(ancestors)-1) + `)`
		for _, a := range ancestors {
			args = append(args, a)
		}
	}
	q += `))`
	var exists bool
	err := s.db.QueryRowContext(ctx, q, args...).Scan(&exists)
	return exists, err
}
