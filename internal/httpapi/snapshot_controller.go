package httpapi

import (
	"mime"
	"net/http"
	"strconv"
	"time"
)

// snapshotController lets users browse, download and delete their backups.
type snapshotController struct {
	srv       *Server
	snapshots SnapshotService
}

func (c *snapshotController) routes() []Route {
	return []Route{
		{"GET", "/v1/snapshots", signedIn, c.list},
		{"DELETE", "/v1/snapshots/{id}", signedIn, c.delete},
		{"GET", "/v1/snapshots/{id}/tree", signedIn, c.tree},
		{"GET", "/v1/snapshots/{id}/download", signedIn, c.download},
	}
}

func (c *snapshotController) list(w http.ResponseWriter, r *http.Request) {
	list, err := c.snapshots.List(r.Context(), principal(r))
	if err != nil {
		c.srv.fail(w, r, err)
		return
	}
	out := make([]snapshotJSON, 0, len(list))
	for _, s := range list {
		out = append(out, toSnapshotJSON(s))
	}
	writeJSON(w, http.StatusOK, map[string]any{"snapshots": out})
}

func (c *snapshotController) delete(w http.ResponseWriter, r *http.Request) {
	if err := c.snapshots.Delete(r.Context(), principal(r), r.PathValue("id")); err != nil {
		c.srv.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (c *snapshotController) tree(w http.ResponseWriter, r *http.Request) {
	self, kids, err := c.snapshots.Browse(r.Context(), principal(r), r.PathValue("id"), r.URL.Query().Get("path"))
	if err != nil {
		c.srv.fail(w, r, err)
		return
	}
	entries := make([]entryJSON, 0, len(kids))
	for _, k := range kids {
		entries = append(entries, toEntryJSON(k))
	}
	writeJSON(w, http.StatusOK, map[string]any{"entry": toEntryJSON(self), "entries": entries})
}

// download streams a file, or a zip of a folder. Content is always sent as an
// attachment with a neutral type, so a stored HTML file can never run in our origin.
func (c *snapshotController) download(w http.ResponseWriter, r *http.Request) {
	d, err := c.snapshots.Download(r.Context(), principal(r), r.PathValue("id"), r.URL.Query().Get("path"))
	if err != nil {
		c.srv.fail(w, r, err)
		return
	}
	name := d.Entry.Name
	if name == "" {
		name = "backup"
	}
	h := w.Header()
	if d.Zip {
		name += ".zip"
		h.Set("Content-Type", "application/zip")
	} else {
		h.Set("Content-Type", "application/octet-stream")
		h.Set("Content-Length", strconv.FormatInt(d.Entry.Size, 10))
	}
	disposition := mime.FormatMediaType("attachment", map[string]string{"filename": name})
	if disposition == "" { // a name it cannot encode: still never inline
		disposition = "attachment"
	}
	h.Set("Content-Disposition", disposition)
	_ = http.NewResponseController(w).SetWriteDeadline(time.Time{}) // large files take long
	w.WriteHeader(http.StatusOK)
	if err := d.Write(w); err != nil {
		// Headers are gone: break the connection so the client sees an incomplete
		// download instead of a file that silently ends early.
		c.srv.log.Error("download failed", "err", err) // restic errors log without file names
		panic(http.ErrAbortHandler)
	}
}
