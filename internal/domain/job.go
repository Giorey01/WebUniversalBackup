package domain

import (
	"encoding/json"
	"time"
)

// Job statuses. Terminal statuses never change again.
const (
	JobQueued                  = "queued"
	JobRunning                 = "running"
	JobCanceling               = "canceling"
	JobSucceeded               = "succeeded"
	JobSucceededWithExclusions = "succeeded_with_exclusions"
	JobFailed                  = "failed"
	JobCanceled                = "canceled"
	JobInterrupted             = "interrupted"
)

func IsTerminal(status string) bool {
	switch status {
	case JobSucceeded, JobSucceededWithExclusions, JobFailed, JobCanceled, JobInterrupted:
		return true
	}
	return false
}

// Job is a unit of long-running work, persisted so it survives restarts.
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

// Exclusion is something a backup could not include, and why.
// A job with exclusions ends as succeeded_with_exclusions, never succeeded.
type Exclusion struct {
	Item   string `json:"item"`
	Reason string `json:"reason"`
}
