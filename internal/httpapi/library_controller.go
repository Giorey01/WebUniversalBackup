package httpapi

import (
	"mime"
	"net/http"
	"time"

	"github.com/giorey01/webuniversalbackup/internal/service"
)

// libraryController serves plain storage: device folders of files kept as they are.
type libraryController struct {
	srv     *Server
	library LibraryService
}

func (c *libraryController) routes() []Route {
	return []Route{
		{"GET", "/v1/library", signedIn, c.devices},
		{"POST", "/v1/library/{device}/plan", signedIn, c.plan},
		{"GET", "/v1/library/{device}/tree", signedIn, c.tree},
		{"GET", "/v1/library/{device}/download", signedIn, c.download},
	}
}

func (c *libraryController) devices(w http.ResponseWriter, r *http.Request) {
	list, err := c.library.Devices(r.Context(), principal(r))
	if err != nil {
		c.srv.fail(w, r, err)
		return
	}
	out := make([]libraryDeviceJSON, 0, len(list))
	for _, d := range list {
		out = append(out, toLibraryDeviceJSON(d))
	}
	writeJSON(w, http.StatusOK, map[string]any{"devices": out})
}

// plan is a dry run from metadata only: nothing is uploaded or changed.
func (c *libraryController) plan(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Files []struct {
			Path       string     `json:"path"`
			Size       int64      `json:"size"`
			ModifiedAt *time.Time `json:"modified_at"`
			SHA256     string     `json:"sha256"`
		} `json:"files"`
	}
	// Up to 100000 files of metadata: far more than the usual 1 MiB.
	if !decodeJSONLimit(w, r, &req, 32<<20) {
		return
	}
	files := make([]service.PlanFile, len(req.Files))
	for i, f := range req.Files {
		files[i] = service.PlanFile{Path: f.Path, Size: f.Size, SHA256: f.SHA256}
		if f.ModifiedAt != nil {
			files[i].ModifiedAt = *f.ModifiedAt
		}
	}
	items, sum, err := c.library.Plan(r.Context(), principal(r), r.PathValue("device"), files)
	if err != nil {
		c.srv.fail(w, r, err)
		return
	}
	type itemJSON struct {
		Path   string `json:"path"`
		Action string `json:"action"`
	}
	out := make([]itemJSON, len(items))
	for i, it := range items {
		out[i] = itemJSON{Path: it.Path, Action: it.Action}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"files": out,
		"summary": map[string]any{"new": sum.New, "changed": sum.Changed, "unchanged": sum.Unchanged,
			"bytes_to_send": sum.BytesToSend},
	})
}

func (c *libraryController) tree(w http.ResponseWriter, r *http.Request) {
	self, kids, err := c.library.Browse(r.Context(), principal(r), r.PathValue("device"), r.URL.Query().Get("path"))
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

// download serves a file (with range requests, so videos can be resumed) or a
// zip of a folder. Always an attachment with a neutral type, as for snapshots.
func (c *libraryController) download(w http.ResponseWriter, r *http.Request) {
	d, err := c.library.Download(r.Context(), principal(r), r.PathValue("device"), r.URL.Query().Get("path"))
	if err != nil {
		c.srv.fail(w, r, err)
		return
	}
	name := d.Entry.Name
	h := w.Header()
	_ = http.NewResponseController(w).SetWriteDeadline(time.Time{})
	if d.File != nil {
		defer d.File.Close()
		h.Set("Content-Type", "application/octet-stream")
		h.Set("Content-Disposition", attachment(name))
		http.ServeContent(w, r, "", d.Entry.ModTime, d.File)
		return
	}
	h.Set("Content-Type", "application/zip")
	h.Set("Content-Disposition", attachment(name+".zip"))
	w.WriteHeader(http.StatusOK)
	if err := d.Zip(w); err != nil {
		c.srv.log.Error("library download failed") // the error can name files: not logged
		panic(http.ErrAbortHandler)
	}
}

// attachment builds a Content-Disposition that never lets the browser show the file inline.
func attachment(name string) string {
	if v := mime.FormatMediaType("attachment", map[string]string{"filename": name}); v != "" {
		return v
	}
	return "attachment"
}
