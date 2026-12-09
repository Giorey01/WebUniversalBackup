package httpapi

import (
	"errors"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strings"
)

// webCSP lets the web app load its own scripts, styles and API, and images from
// data: URLs (the 2FA QR code). Nothing inline, nothing from other origins.
const webCSP = "default-src 'self'; img-src 'self' data: blob:; style-src 'self'; script-src 'self'; " +
	"connect-src 'self'; object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'"

// staticHandler serves the web app from files: existing files as they are, any
// other path as index.html so the client-side router can handle it.
func staticHandler(files fs.FS) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if name == "" {
			name = "index.html"
		}
		f, err := files.Open(name)
		if err == nil {
			if st, statErr := f.Stat(); statErr != nil || st.IsDir() {
				f.Close()
				err = fs.ErrNotExist
			}
		}
		if errors.Is(err, fs.ErrNotExist) && !strings.HasPrefix(name, "assets/") {
			name = "index.html"
			f, err = files.Open(name)
		}
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				http.Error(w, "Not found. (If this is a new install, the web app was not built: run npm run build in web/.)", http.StatusNotFound)
				return
			}
			http.Error(w, "Internal error.", http.StatusInternalServerError)
			return
		}
		defer f.Close()

		h := w.Header()
		if ct := mime.TypeByExtension(path.Ext(name)); ct != "" {
			h.Set("Content-Type", ct)
		}
		if strings.HasPrefix(name, "assets/") {
			h.Set("Cache-Control", "public, max-age=31536000, immutable") // file names carry a content hash
		} else {
			h.Set("Cache-Control", "no-cache")
		}
		h.Set("Content-Security-Policy", webCSP)
		if r.Method == http.MethodHead {
			return
		}
		_, _ = io.Copy(w, f)
	}
}
