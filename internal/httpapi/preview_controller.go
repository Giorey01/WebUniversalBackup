package httpapi

import (
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/giorey01/webuniversalbackup/internal/domain"
	"github.com/giorey01/webuniversalbackup/internal/media"
	"github.com/giorey01/webuniversalbackup/internal/service"
)

// previewController shows plain copies in the browser: thumbnails, files
// shown inline (only types safe to show, by their content) and file details.
type previewController struct {
	srv      *Server
	previews PreviewService
}

func (c *previewController) routes() []Route {
	return []Route{
		{http.MethodGet, "/v1/library/{device}/thumb", signedIn, c.thumb},
		{http.MethodGet, "/v1/library/{device}/view", signedIn, c.view},
		{http.MethodGet, "/v1/library/{device}/info", signedIn, c.info},
		{http.MethodGet, "/v1/gallery", signedIn, c.gallery},
	}
}

// viewCSP lets a shown file display and nothing else: no scripts, no
// navigation, no requests; it may be framed by the app only.
const viewCSP = "default-src 'none'; img-src 'self'; media-src 'self'; style-src 'unsafe-inline'; sandbox; frame-ancestors 'self'"

func (c *previewController) ready(w http.ResponseWriter, r *http.Request) bool {
	if c.previews == nil {
		c.srv.fail(w, r, domain.Unavailable("previews_unavailable", "Previews are not set up on this server."))
		return false
	}
	return true
}

// cacheable lets the browser keep a response when the address names the file's
// version (?v=…), which changes with the file.
func cacheable(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("v") != "" {
		w.Header().Set("Cache-Control", "private, max-age=604800, immutable")
	}
}

func (c *previewController) thumb(w http.ResponseWriter, r *http.Request) {
	if !c.ready(w, r) {
		return
	}
	q := r.URL.Query()
	file, mod, err := c.previews.Thumbnail(r.Context(), principal(r), r.PathValue("device"), q.Get("path"), q.Get("version"), q.Get("size"))
	if err != nil {
		c.srv.fail(w, r, err)
		return
	}
	f, err := os.Open(file)
	if err != nil {
		c.srv.fail(w, r, err)
		return
	}
	defer f.Close()
	h := w.Header()
	h.Set("Content-Type", "image/jpeg")
	h.Set("Content-Security-Policy", viewCSP)
	cacheable(w, r)
	http.ServeContent(w, r, "", mod, f)
}

func (c *previewController) view(w http.ResponseWriter, r *http.Request) {
	if !c.ready(w, r) {
		return
	}
	q := r.URL.Query()
	open := c.previews.View
	download := q.Get("download") == "1"
	if download {
		open = c.previews.Open
	}
	vf, err := open(r.Context(), principal(r), r.PathValue("device"), q.Get("path"), q.Get("version"))
	if err != nil {
		c.srv.fail(w, r, err)
		return
	}
	defer vf.File.Close()
	_ = http.NewResponseController(w).SetWriteDeadline(time.Time{})
	h := w.Header()
	if download {
		h.Set("Content-Type", "application/octet-stream")
		h.Set("Content-Disposition", attachment(vf.Name))
	} else {
		h.Set("Content-Type", vf.MIME)
		h.Set("Content-Disposition", strings.Replace(attachment(vf.Name), "attachment", "inline", 1))
		h.Set("Content-Security-Policy", viewCSP)
		cacheable(w, r)
	}
	http.ServeContent(w, r, "", vf.ModTime, vf.File)
}

type fileVersionJSON struct {
	Version    string    `json:"version"`
	Size       int64     `json:"size"`
	ModifiedAt time.Time `json:"modified_at"`
	ArchivedAt time.Time `json:"archived_at"`
}

type fileMediaJSON struct {
	Kind       string     `json:"kind"`
	MIME       string     `json:"mime,omitempty"`
	Width      int        `json:"width,omitempty"`
	Height     int        `json:"height,omitempty"`
	TakenAt    *time.Time `json:"taken_at,omitempty"`
	Camera     string     `json:"camera,omitempty"`
	Lat        *float64   `json:"lat,omitempty"`
	Lon        *float64   `json:"lon,omitempty"`
	Duration   float64    `json:"duration,omitempty"`
	Viewable   bool       `json:"viewable"`
	Thumbnable bool       `json:"thumbnail"`
}

type fileInfoJSON struct {
	Path       string            `json:"path"`
	Name       string            `json:"name"`
	Size       int64             `json:"size"`
	ModifiedAt time.Time         `json:"modified_at"`
	BackedUpAt *time.Time        `json:"backed_up_at,omitempty"`
	SHA256     string            `json:"sha256,omitempty"`
	Category   string            `json:"category"`
	Versions   []fileVersionJSON `json:"versions"`
	Media      fileMediaJSON     `json:"media"`
}

func toFileInfoJSON(d service.FileDetails) fileInfoJSON {
	out := fileInfoJSON{Path: d.Entry.Path, Name: d.Entry.Name, Size: d.Entry.Size, ModifiedAt: d.Entry.ModTime,
		Category: domain.CategoryOf(d.Entry.Path), Versions: []fileVersionJSON{}}
	if d.Record != nil {
		out.SHA256 = d.Record.SHA256
		t := d.Record.UpdatedAt
		out.BackedUpAt = &t
	}
	for i := len(d.Versions) - 1; i >= 0; i-- { // newest first
		v := d.Versions[i]
		out.Versions = append(out.Versions, fileVersionJSON{Version: v.StoredPath, Size: v.Size, ModifiedAt: v.ModTime, ArchivedAt: v.ArchivedAt})
	}
	m := d.Media
	out.Media = fileMediaJSON{Kind: string(m.Kind), MIME: m.MIME, Width: m.Width, Height: m.Height, TakenAt: m.TakenAt,
		Camera: m.Camera, Lat: m.Lat, Lon: m.Lon, Duration: m.Duration,
		Viewable: m.Kind != media.NotShown, Thumbnable: m.Kind == media.Image || m.Kind == media.Video}
	if out.Media.Kind == "" {
		out.Media.Kind = "other"
	}
	return out
}

func (c *previewController) info(w http.ResponseWriter, r *http.Request) {
	if !c.ready(w, r) {
		return
	}
	d, err := c.previews.Details(r.Context(), principal(r), r.PathValue("device"), r.URL.Query().Get("path"))
	if err != nil {
		c.srv.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toFileInfoJSON(d))
}

type galleryItemJSON struct {
	Device     string    `json:"device"`
	Path       string    `json:"path"`
	Size       int64     `json:"size"`
	ModifiedAt time.Time `json:"modified_at"`
	Date       time.Time `json:"date"`
	DateSource string    `json:"date_source"`
}

type galleryMonthJSON struct {
	Month  string `json:"month"`
	Count  int    `json:"count"`
	Offset int    `json:"offset"`
}

type galleryJSON struct {
	Items   []galleryItemJSON  `json:"items"`
	Total   int                `json:"total"`
	Months  []galleryMonthJSON `json:"months"`
	Reading int                `json:"reading"`
}

func (c *previewController) gallery(w http.ResponseWriter, r *http.Request) {
	if !c.ready(w, r) {
		return
	}
	q := r.URL.Query()
	offset, _ := strconv.Atoi(q.Get("offset"))
	limit, _ := strconv.Atoi(q.Get("limit"))
	g, err := c.previews.Gallery(r.Context(), principal(r), q.Get("device"), offset, limit)
	if err != nil {
		c.srv.fail(w, r, err)
		return
	}
	out := galleryJSON{Total: g.Total, Reading: g.Reading, Items: make([]galleryItemJSON, len(g.Items)), Months: make([]galleryMonthJSON, len(g.Months))}
	for i, it := range g.Items {
		out.Items[i] = galleryItemJSON{Device: it.Device, Path: it.File.Path, Size: it.File.Size,
			ModifiedAt: it.File.ModTime.UTC(), Date: it.Date.UTC(), DateSource: it.Source}
	}
	for i, m := range g.Months {
		out.Months[i] = galleryMonthJSON(m)
	}
	writeJSON(w, http.StatusOK, out)
}
