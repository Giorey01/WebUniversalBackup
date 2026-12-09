package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/giorey01/webuniversalbackup/internal/jobs"
	"github.com/giorey01/webuniversalbackup/internal/store"
)

type jobJSON struct {
	ID         string          `json:"id"`
	Kind       string          `json:"kind"`
	Status     string          `json:"status"`
	Params     json.RawMessage `json:"params"`
	Progress   json.RawMessage `json:"progress"`
	Result     json.RawMessage `json:"result,omitempty"`
	Error      string          `json:"error,omitempty"`
	CreatedAt  string          `json:"created_at"`
	UpdatedAt  string          `json:"updated_at"`
	StartedAt  *string         `json:"started_at,omitempty"`
	FinishedAt *string         `json:"finished_at,omitempty"`
}

func toJobJSON(j store.Job) jobJSON {
	return jobJSON{
		ID: j.ID, Kind: j.Kind, Status: j.Status, Params: j.Params, Progress: j.Progress,
		Result: j.Result, Error: j.Error,
		CreatedAt: j.CreatedAt.Format(time.RFC3339Nano), UpdatedAt: j.UpdatedAt.Format(time.RFC3339Nano),
		StartedAt: timePtr(j.StartedAt), FinishedAt: timePtr(j.FinishedAt),
	}
}

func (s *Server) listJobs(w http.ResponseWriter, r *http.Request) {
	limit := 50
	if v := r.URL.Query().Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 200 {
			writeError(w, http.StatusBadRequest, "invalid_request", "limit must be a number from 1 to 200.")
			return
		}
		limit = n
	}
	list, err := s.store.ListUserJobs(r.Context(), userFrom(r.Context()).ID, limit+1, r.URL.Query().Get("before"))
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	resp := map[string]any{}
	if len(list) > limit {
		list = list[:limit]
		resp["next_before"] = list[limit-1].ID
	}
	out := make([]jobJSON, 0, len(list))
	for _, j := range list {
		out = append(out, toJobJSON(j))
	}
	resp["jobs"] = out
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) createJob(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Kind   string          `json:"kind"`
		Params json.RawMessage `json:"params"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	key := r.Header.Get("Idempotency-Key")
	if len(key) > 200 {
		writeError(w, http.StatusBadRequest, "invalid_request", "Idempotency-Key must be at most 200 characters.")
		return
	}
	job, created, err := s.jobs.Create(r.Context(), userFrom(r.Context()).ID, req.Kind, req.Params, key)
	switch {
	case errors.Is(err, jobs.ErrUnknownKind):
		writeError(w, http.StatusBadRequest, "unknown_kind", fmt.Sprintf("There is no job kind %q.", req.Kind))
		return
	case errors.Is(err, jobs.ErrInvalidParams):
		writeError(w, http.StatusBadRequest, "invalid_params", err.Error())
		return
	case err != nil:
		s.internalError(w, r, err)
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusAccepted
		w.Header().Set("Location", "/v1/jobs/"+job.ID)
	}
	writeJSON(w, status, toJobJSON(job))
}

func (s *Server) getJob(w http.ResponseWriter, r *http.Request) {
	job, err := s.store.GetUserJob(r.Context(), userFrom(r.Context()).ID, r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "You have no job with this id.")
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toJobJSON(job))
}

func (s *Server) cancelJob(w http.ResponseWriter, r *http.Request) {
	job, err := s.jobs.Cancel(r.Context(), userFrom(r.Context()).ID, r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "You have no job with this id.")
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toJobJSON(job))
}

const heartbeatEvery = 15 * time.Second

func (s *Server) followJob(w http.ResponseWriter, r *http.Request) {
	userID := userFrom(r.Context()).ID
	id := r.PathValue("id")
	// Subscribe before reading, so no update between the two is lost.
	sub := s.jobs.Broker().Subscribe(id)
	defer sub.Close()

	job, err := s.store.GetUserJob(r.Context(), userID, id)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "You have no job with this id.")
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}

	rc := http.NewResponseController(w)
	_ = rc.SetWriteDeadline(time.Time{}) // streams outlive the server's write timeout
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	send := func(j store.Job) bool {
		raw, _ := json.Marshal(toJobJSON(j))
		if _, err := fmt.Fprintf(w, "event: job\ndata: %s\n\n", raw); err != nil {
			return false
		}
		return rc.Flush() == nil
	}
	if !send(job) || store.IsTerminal(job.Status) {
		return
	}

	heartbeat := time.NewTicker(heartbeatEvery)
	defer heartbeat.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-heartbeat.C:
			if _, err := fmt.Fprint(w, ": keep-alive\n\n"); err != nil || rc.Flush() != nil {
				return
			}
		case j := <-sub.C:
			if j.UserID != userID {
				return
			}
			if !send(j) || store.IsTerminal(j.Status) {
				return
			}
		}
	}
}
