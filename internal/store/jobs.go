package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

// Job statuses. Terminal statuses never change again.
const (
	StatusQueued                  = "queued"
	StatusRunning                 = "running"
	StatusCanceling               = "canceling"
	StatusSucceeded               = "succeeded"
	StatusSucceededWithExclusions = "succeeded_with_exclusions"
	StatusFailed                  = "failed"
	StatusCanceled                = "canceled"
	StatusInterrupted             = "interrupted"
)

func IsTerminal(status string) bool {
	switch status {
	case StatusSucceeded, StatusSucceededWithExclusions, StatusFailed, StatusCanceled, StatusInterrupted:
		return true
	}
	return false
}

type Job struct {
	ID             string
	UserID         string
	Kind           string
	Status         string
	Params         json.RawMessage
	Progress       json.RawMessage
	Result         json.RawMessage
	Error          string
	IdempotencyKey string
	CreatedAt      time.Time
	UpdatedAt      time.Time
	StartedAt      *time.Time
	FinishedAt     *time.Time
}

const jobColumns = `id, user_id, kind, status, params, progress, result, error, idempotency_key,
	created_at, updated_at, started_at, finished_at`

func scanJob(row interface{ Scan(...any) error }) (Job, error) {
	var j Job
	var params, progress string
	var result, errMsg, idem, started, finished sql.NullString
	var created, updated string
	err := row.Scan(&j.ID, &j.UserID, &j.Kind, &j.Status, &params, &progress, &result, &errMsg, &idem,
		&created, &updated, &started, &finished)
	if errors.Is(err, sql.ErrNoRows) {
		return Job{}, ErrNotFound
	}
	if err != nil {
		return Job{}, err
	}
	j.Params, j.Progress = json.RawMessage(params), json.RawMessage(progress)
	if result.Valid {
		j.Result = json.RawMessage(result.String)
	}
	j.Error, j.IdempotencyKey = errMsg.String, idem.String
	j.CreatedAt, j.UpdatedAt = parseTime(created), parseTime(updated)
	j.StartedAt, j.FinishedAt = parseNullTime(started), parseNullTime(finished)
	return j, nil
}

func nullString(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// CreateJob inserts a queued job. If idempotencyKey is set and the user already has a job
// with that key, the existing job is returned with created=false.
func (s *Store) CreateJob(ctx context.Context, userID, kind string, params json.RawMessage, idempotencyKey string) (job Job, created bool, err error) {
	if len(params) == 0 {
		params = json.RawMessage(`{}`)
	}
	ts := now()
	id := NewID()
	_, err = s.db.ExecContext(ctx, `
		INSERT INTO jobs (id, user_id, kind, status, params, idempotency_key, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		id, userID, kind, StatusQueued, string(params), nullString(idempotencyKey), ts, ts)
	if isUniqueViolation(err) && idempotencyKey != "" {
		j, err := scanJob(s.db.QueryRowContext(ctx,
			`SELECT `+jobColumns+` FROM jobs WHERE user_id = ? AND idempotency_key = ?`, userID, idempotencyKey))
		return j, false, err
	}
	if err != nil {
		return Job{}, false, err
	}
	j, err := s.GetJob(ctx, id)
	return j, true, err
}

func (s *Store) GetJob(ctx context.Context, id string) (Job, error) {
	return scanJob(s.db.QueryRowContext(ctx, `SELECT `+jobColumns+` FROM jobs WHERE id = ?`, id))
}

// GetUserJob returns the job only if it belongs to userID.
func (s *Store) GetUserJob(ctx context.Context, userID, id string) (Job, error) {
	return scanJob(s.db.QueryRowContext(ctx,
		`SELECT `+jobColumns+` FROM jobs WHERE id = ? AND user_id = ?`, id, userID))
}

// ListUserJobs lists a user's jobs, newest first. before is an optional cursor (a job id).
func (s *Store) ListUserJobs(ctx context.Context, userID string, limit int, before string) ([]Job, error) {
	q := `SELECT ` + jobColumns + ` FROM jobs WHERE user_id = ?`
	args := []any{userID}
	if before != "" {
		q += ` AND (created_at, id) < (SELECT created_at, id FROM jobs WHERE id = ? AND user_id = ?)`
		args = append(args, before, userID)
	}
	q += ` ORDER BY created_at DESC, id DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Job{}
	for rows.Next() {
		j, err := scanJob(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, j)
	}
	return out, rows.Err()
}

// ClaimNextJob atomically moves the oldest queued job to running and returns it.
// It returns ErrNotFound when the queue is empty.
func (s *Store) ClaimNextJob(ctx context.Context) (Job, error) {
	ts := now()
	return scanJob(s.db.QueryRowContext(ctx, `
		UPDATE jobs SET status = ?, started_at = ?, updated_at = ?
		WHERE id = (SELECT id FROM jobs WHERE status = ? ORDER BY created_at, id LIMIT 1)
		RETURNING `+jobColumns, StatusRunning, ts, ts, StatusQueued))
}

func (s *Store) UpdateJobProgress(ctx context.Context, id string, progress json.RawMessage) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE jobs SET progress = ?, updated_at = ? WHERE id = ? AND status IN (?, ?)`,
		string(progress), now(), id, StatusRunning, StatusCanceling)
	return err
}

// FinishJob sets a terminal status. It does nothing if the job is already terminal.
func (s *Store) FinishJob(ctx context.Context, id, status string, result json.RawMessage, errMsg string) error {
	var res any
	if len(result) > 0 {
		res = string(result)
	}
	ts := now()
	_, err := s.db.ExecContext(ctx, `
		UPDATE jobs SET status = ?, result = ?, error = ?, finished_at = ?, updated_at = ?
		WHERE id = ? AND status IN (?, ?, ?)`,
		status, res, nullString(errMsg), ts, ts, id, StatusQueued, StatusRunning, StatusCanceling)
	return err
}

// RequestCancel cancels a queued job immediately or marks a running job as canceling.
// It returns the job's status after the request.
func (s *Store) RequestCancel(ctx context.Context, userID, id string) (string, error) {
	ts := now()
	_, err := s.db.ExecContext(ctx, `
		UPDATE jobs SET
			status = CASE status WHEN ? THEN ? ELSE ? END,
			finished_at = CASE status WHEN ? THEN ? ELSE finished_at END,
			updated_at = ?
		WHERE id = ? AND user_id = ? AND status IN (?, ?)`,
		StatusQueued, StatusCanceled, StatusCanceling,
		StatusQueued, ts,
		ts, id, userID, StatusQueued, StatusRunning)
	if err != nil {
		return "", err
	}
	j, err := s.GetUserJob(ctx, userID, id)
	if err != nil {
		return "", err
	}
	return j.Status, nil
}

// MarkInterrupted flags jobs left running by a previous process. Call once at startup,
// before any worker starts.
func (s *Store) MarkInterrupted(ctx context.Context) (int64, error) {
	ts := now()
	res, err := s.db.ExecContext(ctx, `
		UPDATE jobs SET status = ?, error = ?, finished_at = ?, updated_at = ?
		WHERE status IN (?, ?)`,
		StatusInterrupted, "the server stopped while this job was running", ts, ts,
		StatusRunning, StatusCanceling)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
