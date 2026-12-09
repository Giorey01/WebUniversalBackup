package httpapi

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/giorey01/webuniversalbackup/internal/service"
)

// maxChunk is the largest body accepted by one chunk request. Clients send files
// in chunks of at most this size, so a dropped connection costs little.
const maxChunk = 64 << 20

// uploadController receives files from browsers and other clients.
type uploadController struct {
	srv     *Server
	uploads UploadService
}

func (c *uploadController) routes() []Route {
	return []Route{
		{"GET", "/v1/uploads", signedIn, c.list},
		{"POST", "/v1/uploads", signedIn, c.create},
		{"GET", "/v1/uploads/{id}", signedIn, c.get},
		{"DELETE", "/v1/uploads/{id}", signedIn, c.abort},
		{"POST", "/v1/uploads/{id}/files", signedIn, c.addFile},
		{"PUT", "/v1/uploads/{id}/files/{file_id}", signedIn, c.writeChunk},
		{"POST", "/v1/uploads/{id}/commit", signedIn, c.commit},
	}
}

func (c *uploadController) list(w http.ResponseWriter, r *http.Request) {
	list, err := c.uploads.List(r.Context(), principal(r))
	if err != nil {
		c.srv.fail(w, r, err)
		return
	}
	out := make([]uploadJSON, 0, len(list))
	for _, u := range list {
		out = append(out, toUploadJSON(u))
	}
	writeJSON(w, http.StatusOK, map[string]any{"uploads": out})
}

func (c *uploadController) create(w http.ResponseWriter, r *http.Request) {
	var req struct {
		DeviceName string `json:"device_name"`
		Mode       string `json:"mode"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	up, err := c.uploads.Create(r.Context(), principal(r), req.DeviceName, req.Mode)
	if err != nil {
		c.srv.fail(w, r, err)
		return
	}
	w.Header().Set("Location", "/v1/uploads/"+up.ID)
	writeJSON(w, http.StatusCreated, toUploadJSON(up))
}

func (c *uploadController) get(w http.ResponseWriter, r *http.Request) {
	up, files, err := c.uploads.Get(r.Context(), principal(r), r.PathValue("id"))
	if err != nil {
		c.srv.fail(w, r, err)
		return
	}
	out := toUploadJSON(up)
	out.Files = make([]uploadFileJSON, 0, len(files))
	for _, f := range files {
		out.Files = append(out.Files, toUploadFileJSON(f))
	}
	writeJSON(w, http.StatusOK, out)
}

func (c *uploadController) abort(w http.ResponseWriter, r *http.Request) {
	if err := c.uploads.Abort(r.Context(), principal(r), r.PathValue("id")); err != nil {
		c.srv.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (c *uploadController) addFile(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Path       string     `json:"path"`
		Size       *int64     `json:"size"`
		ModifiedAt *time.Time `json:"modified_at"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.Size == nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "Send the file's size in bytes.")
		return
	}
	f, err := c.uploads.AddFile(r.Context(), principal(r), r.PathValue("id"), service.AddFileInput{
		Path: req.Path, Size: *req.Size, ModifiedAt: req.ModifiedAt,
	})
	if err != nil {
		c.srv.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, toUploadFileJSON(f))
}

func (c *uploadController) writeChunk(w http.ResponseWriter, r *http.Request) {
	offset, err := strconv.ParseInt(r.URL.Query().Get("offset"), 10, 64)
	if err != nil || offset < 0 {
		writeError(w, http.StatusBadRequest, "invalid_request", "Send ?offset= with the position of the first byte of this chunk.")
		return
	}
	// A 64 MiB chunk on a slow mobile link needs more than the server's default timeout.
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(15 * time.Minute))
	body := http.MaxBytesReader(w, r.Body, maxChunk)
	f, err := c.uploads.WriteChunk(r.Context(), principal(r), r.PathValue("id"), r.PathValue("file_id"), offset, body)
	var tooBig *http.MaxBytesError
	if errors.As(err, &tooBig) {
		writeError(w, http.StatusRequestEntityTooLarge, "chunk_too_large",
			"A chunk may be at most 64 MiB. The bytes before the limit were kept; continue from the file's received count.")
		return
	}
	if err != nil {
		c.srv.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toUploadFileJSON(f))
}

func (c *uploadController) commit(w http.ResponseWriter, r *http.Request) {
	var req struct {
		DryRun bool `json:"dry_run"`
	}
	if r.ContentLength != 0 && !decodeJSON(w, r, &req) { // the body is optional
		return
	}
	job, err := c.uploads.Commit(r.Context(), principal(r), r.PathValue("id"), req.DryRun)
	if err != nil {
		c.srv.fail(w, r, err)
		return
	}
	w.Header().Set("Location", "/v1/jobs/"+job.ID)
	writeJSON(w, http.StatusAccepted, toJobJSON(job))
}
