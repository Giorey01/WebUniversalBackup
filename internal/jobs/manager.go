// Package jobs runs persistent background jobs: it claims queued jobs from the store,
// runs the handler for their kind, records progress and publishes updates to subscribers.
package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/giorey01/webuniversalbackup/internal/store"
)

// Outcome is what a handler returns when it finishes without error.
type Outcome struct {
	// Result is stored as the job's result. It must marshal to a JSON object.
	Result any
	// Exclusions lists what could not be included. A non-empty list makes the job
	// end as succeeded_with_exclusions instead of succeeded.
	Exclusions []Exclusion
}

type Exclusion struct {
	Item   string `json:"item"`
	Reason string `json:"reason"`
}

// Progress is reported by handlers while they run.
type Progress struct {
	Phase      string `json:"phase,omitempty"`
	Message    string `json:"message,omitempty"`
	Done       int64  `json:"done,omitempty"`
	Total      int64  `json:"total,omitempty"`
	Unit       string `json:"unit,omitempty"`
	BytesDone  int64  `json:"bytes_done,omitempty"`
	BytesTotal int64  `json:"bytes_total,omitempty"`
}

// Run is passed to a handler. Report must not be called after the handler returns.
type Run struct {
	Job    store.Job
	Report func(Progress)
}

// Handler executes one kind of job. It must return promptly when ctx is canceled,
// returning ctx.Err() (or an error wrapping it).
type Handler interface {
	// ValidateParams checks a job's params when the job is created.
	ValidateParams(params json.RawMessage) error
	Run(ctx context.Context, run Run) (Outcome, error)
}

// ErrInvalidParams wraps validation errors so the API can answer 400.
var ErrInvalidParams = errors.New("invalid params")

// ErrUnknownKind is returned when no handler is registered for a kind.
var ErrUnknownKind = errors.New("unknown job kind")

type Manager struct {
	store    *store.Store
	log      *slog.Logger
	workers  int
	handlers map[string]Handler
	broker   *Broker
	wake     chan struct{}

	mu      sync.Mutex
	running map[string]context.CancelFunc
}

func NewManager(st *store.Store, log *slog.Logger, workers int) *Manager {
	if workers < 1 {
		workers = 1
	}
	return &Manager{
		store:    st,
		log:      log,
		workers:  workers,
		handlers: map[string]Handler{},
		broker:   NewBroker(),
		wake:     make(chan struct{}, 1),
		running:  map[string]context.CancelFunc{},
	}
}

func (m *Manager) Register(kind string, h Handler) { m.handlers[kind] = h }

func (m *Manager) Kinds() []string {
	out := make([]string, 0, len(m.handlers))
	for k := range m.handlers {
		out = append(out, k)
	}
	return out
}

func (m *Manager) Broker() *Broker { return m.broker }

// Create validates and enqueues a job.
func (m *Manager) Create(ctx context.Context, userID, kind string, params json.RawMessage, idempotencyKey string) (store.Job, bool, error) {
	h, ok := m.handlers[kind]
	if !ok {
		return store.Job{}, false, ErrUnknownKind
	}
	if len(params) == 0 {
		params = json.RawMessage(`{}`)
	}
	if err := h.ValidateParams(params); err != nil {
		return store.Job{}, false, fmt.Errorf("%w: %v", ErrInvalidParams, err)
	}
	job, created, err := m.store.CreateJob(ctx, userID, kind, params, idempotencyKey)
	if err != nil {
		return store.Job{}, false, err
	}
	if created {
		m.broker.Publish(job)
		m.notify()
	}
	return job, created, nil
}

// Cancel requests cancellation of a user's job.
func (m *Manager) Cancel(ctx context.Context, userID, id string) (store.Job, error) {
	status, err := m.store.RequestCancel(ctx, userID, id)
	if err != nil {
		return store.Job{}, err
	}
	if status == store.StatusCanceling {
		m.mu.Lock()
		if cancel, ok := m.running[id]; ok {
			cancel()
		}
		m.mu.Unlock()
	}
	job, err := m.store.GetUserJob(ctx, userID, id)
	if err == nil {
		m.broker.Publish(job)
	}
	return job, err
}

func (m *Manager) notify() {
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

// Start recovers jobs interrupted by a previous run and starts the workers.
// Workers stop when ctx is canceled; Start returns a function that waits for them.
func (m *Manager) Start(ctx context.Context) (wait func(), err error) {
	n, err := m.store.MarkInterrupted(ctx)
	if err != nil {
		return nil, fmt.Errorf("recover interrupted jobs: %w", err)
	}
	if n > 0 {
		m.log.Warn("jobs interrupted by previous shutdown", "count", n)
	}
	var wg sync.WaitGroup
	for i := 0; i < m.workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			m.workerLoop(ctx)
		}()
	}
	m.notify()
	return wg.Wait, nil
}

func (m *Manager) workerLoop(ctx context.Context) {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		// Drain the queue before sleeping.
		for ctx.Err() == nil {
			job, err := m.store.ClaimNextJob(ctx)
			if errors.Is(err, store.ErrNotFound) {
				break
			}
			if err != nil {
				if ctx.Err() == nil {
					m.log.Error("claim job", "err", err)
				}
				break
			}
			m.runJob(ctx, job)
		}
		select {
		case <-ctx.Done():
			return
		case <-m.wake:
		case <-ticker.C:
		}
	}
}

func (m *Manager) runJob(parent context.Context, job store.Job) {
	log := m.log.With("job_id", job.ID, "kind", job.Kind)
	m.broker.Publish(job)

	h, ok := m.handlers[job.Kind]
	if !ok {
		m.finish(job.ID, store.StatusFailed, nil, "no handler for this job kind")
		return
	}

	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	m.mu.Lock()
	m.running[job.ID] = cancel
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		delete(m.running, job.ID)
		m.mu.Unlock()
	}()

	// A cancel may have arrived between claim and registration.
	if cur, err := m.store.GetJob(ctx, job.ID); err == nil && cur.Status == store.StatusCanceling {
		cancel()
	}

	var lastWrite time.Time
	var unsaved json.RawMessage
	report := func(p Progress) {
		raw, err := json.Marshal(p)
		if err != nil {
			return
		}
		// Persist at most twice a second; publish every update.
		unsaved = raw
		if time.Since(lastWrite) > 500*time.Millisecond {
			lastWrite = time.Now()
			if err := m.store.UpdateJobProgress(context.WithoutCancel(ctx), job.ID, raw); err != nil {
				log.Error("save progress", "err", err)
			}
			unsaved = nil
		}
		job.Progress = raw
		if ctx.Err() != nil {
			job.Status = store.StatusCanceling
		}
		job.UpdatedAt = time.Now().UTC()
		m.broker.Publish(job)
	}

	log.Info("job started")
	outcome, err := m.safeRun(ctx, h, Run{Job: job, Report: report})
	if unsaved != nil {
		if err := m.store.UpdateJobProgress(context.WithoutCancel(ctx), job.ID, unsaved); err != nil {
			log.Error("save progress", "err", err)
		}
	}
	switch {
	case err != nil && parent.Err() != nil:
		// Shutting down. If this write fails too, MarkInterrupted catches it on next start.
		m.finish(job.ID, store.StatusInterrupted, nil, "the server stopped while this job was running")
		log.Warn("job interrupted by shutdown")
	case err != nil && ctx.Err() != nil:
		m.finish(job.ID, store.StatusCanceled, nil, "")
		log.Info("job canceled")
	case err != nil:
		m.finish(job.ID, store.StatusFailed, nil, err.Error())
		log.Warn("job failed", "err", err)
	default:
		status := store.StatusSucceeded
		result := map[string]any{}
		if outcome.Result != nil {
			raw, _ := json.Marshal(outcome.Result)
			_ = json.Unmarshal(raw, &result)
		}
		if len(outcome.Exclusions) > 0 {
			status = store.StatusSucceededWithExclusions
			result["exclusions"] = outcome.Exclusions
		}
		raw, _ := json.Marshal(result)
		m.finish(job.ID, status, raw, "")
		log.Info("job finished", "status", status)
	}
}

func (m *Manager) safeRun(ctx context.Context, h Handler, run Run) (out Outcome, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("internal error: %v", r)
		}
	}()
	return h.Run(ctx, run)
}

func (m *Manager) finish(id, status string, result json.RawMessage, errMsg string) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := m.store.FinishJob(ctx, id, status, result, errMsg); err != nil {
		m.log.Error("finish job", "job_id", id, "err", err)
		return
	}
	if job, err := m.store.GetJob(ctx, id); err == nil {
		m.broker.Publish(job)
	}
}
