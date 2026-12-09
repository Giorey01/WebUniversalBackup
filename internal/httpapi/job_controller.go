package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/giorey01/webuniversalbackup/internal/domain"
	"github.com/giorey01/webuniversalbackup/internal/jobs"
)

// jobController starts, reads, cancels and streams jobs.
type jobController struct {
	srv  *Server
	jobs JobService
}

func (c *jobController) routes() []Route {
	return []Route{
		{"GET", "/v1/jobs", signedIn, c.list},
		{"POST", "/v1/jobs", signedIn, c.create},
		{"GET", "/v1/jobs/{id}", signedIn, c.get},
		{"POST", "/v1/jobs/{id}/cancel", signedIn, c.cancel},
		{"GET", "/v1/jobs/{id}/events", signedIn, c.follow},
	}
}

var errNoJob = domain.NotFound("You have no job with this id.")

// jobErr turns storage and engine errors into errors meant for the caller.
func jobErr(err error) error {
	switch {
	case errors.Is(err, domain.ErrNotFound):
		return errNoJob
	case errors.Is(err, jobs.ErrUnknownKind):
		return domain.Invalid("unknown_kind", "There is no job kind with this name. See CreateJobRequest.kind in /v1/openapi.yaml.")
	case errors.Is(err, jobs.ErrInvalidParams):
		return domain.Invalid("invalid_params", err.Error())
	}
	return err
}

func (c *jobController) list(w http.ResponseWriter, r *http.Request) {
	limit := 50
	if v := r.URL.Query().Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 200 {
			writeError(w, http.StatusBadRequest, "invalid_request", "limit must be a number from 1 to 200.")
			return
		}
		limit = n
	}
	list, err := c.jobs.List(r.Context(), principal(r).User.ID, limit+1, r.URL.Query().Get("before"))
	if err != nil {
		c.srv.fail(w, r, err)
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

func (c *jobController) create(w http.ResponseWriter, r *http.Request) {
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
	job, created, err := c.jobs.Create(r.Context(), principal(r).User.ID, req.Kind, req.Params, key)
	if err != nil {
		c.srv.fail(w, r, jobErr(err))
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusAccepted
		w.Header().Set("Location", "/v1/jobs/"+job.ID)
	}
	writeJSON(w, status, toJobJSON(job))
}

func (c *jobController) get(w http.ResponseWriter, r *http.Request) {
	job, err := c.jobs.Get(r.Context(), principal(r).User.ID, r.PathValue("id"))
	if err != nil {
		c.srv.fail(w, r, jobErr(err))
		return
	}
	writeJSON(w, http.StatusOK, toJobJSON(job))
}

func (c *jobController) cancel(w http.ResponseWriter, r *http.Request) {
	job, err := c.jobs.Cancel(r.Context(), principal(r).User.ID, r.PathValue("id"))
	if err != nil {
		c.srv.fail(w, r, jobErr(err))
		return
	}
	writeJSON(w, http.StatusOK, toJobJSON(job))
}

const heartbeatEvery = 15 * time.Second

// follow streams the job as Server-Sent Events until it reaches a final status.
func (c *jobController) follow(w http.ResponseWriter, r *http.Request) {
	userID := principal(r).User.ID
	id := r.PathValue("id")
	// Subscribe before reading, so no update between the two is lost.
	sub := c.jobs.Subscribe(id)
	defer sub.Close()

	job, err := c.jobs.Get(r.Context(), userID, id)
	if err != nil {
		c.srv.fail(w, r, jobErr(err))
		return
	}

	rc := http.NewResponseController(w)
	_ = rc.SetWriteDeadline(time.Time{}) // streams outlive the server's write timeout
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	send := func(j domain.Job) bool {
		raw, _ := json.Marshal(toJobJSON(j))
		if _, err := fmt.Fprintf(w, "event: job\ndata: %s\n\n", raw); err != nil {
			return false
		}
		return rc.Flush() == nil
	}
	if !send(job) || domain.IsTerminal(job.Status) {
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
			if !send(j) || domain.IsTerminal(j.Status) {
				return
			}
		}
	}
}
