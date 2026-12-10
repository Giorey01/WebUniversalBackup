// Package httpapi is the HTTP layer: routing, middleware and thin controllers that
// decode requests, call a service and encode the answer. The operations must match
// api/openapi.yaml; TestRoutesMatchContract enforces it.
package httpapi

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/giorey01/webuniversalbackup/internal/config"
)

type Server struct {
	cfg config.Config
	log *slog.Logger
	svc Services

	system  *systemController
	auth    *authController
	account *accountController
	users   *userController
	jobs    *jobController

	uploads   *uploadController
	snapshots *snapshotController
	library   *libraryController
	devices   *deviceController
	live      *liveController
	agents    *agentController
	clouds    *cloudController
	previews  *previewController
}

func New(cfg config.Config, svc Services, log *slog.Logger, version string) *Server {
	s := &Server{cfg: cfg, log: log, svc: svc}
	s.system = &systemController{health: svc.Health, version: version}
	s.auth = &authController{srv: s, accounts: svc.Accounts}
	s.account = &accountController{srv: s, accounts: svc.Accounts}
	s.users = &userController{srv: s, accounts: svc.Accounts}
	s.jobs = &jobController{srv: s, jobs: svc.Jobs}
	s.uploads = &uploadController{srv: s, uploads: svc.Uploads}
	s.snapshots = &snapshotController{srv: s, snapshots: svc.Snapshots}
	s.library = &libraryController{srv: s, library: svc.Library}
	s.devices = &deviceController{srv: s, devices: svc.Devices}
	s.live = &liveController{srv: s, presence: svc.Presence, wifi: svc.WiFi}
	s.agents = &agentController{srv: s, builds: svc.Agents}
	s.clouds = &cloudController{srv: s, clouds: svc.Clouds}
	s.previews = &previewController{srv: s, previews: svc.Previews}
	return s
}

// Route is one operation of the API.
type Route struct {
	Method  string
	Path    string
	Auth    access
	Handler http.HandlerFunc
}

type access int

// The zero value is not a level: a route that forgets to declare one is refused
// when the handler is built, instead of silently becoming public.
const (
	_ access = iota
	public
	signedIn
	adminOnly
	// enrolling routes stay open to signed-in users without two-factor
	// authentication when the server requires it, so they can set it up.
	enrolling
)

// Routes lists every operation, grouped by controller.
func (s *Server) Routes() []Route {
	var all []Route
	for _, group := range [][]Route{
		s.system.routes(), s.auth.routes(), s.account.routes(), s.users.routes(), s.jobs.routes(),
		s.uploads.routes(), s.snapshots.routes(), s.library.routes(), s.devices.routes(), s.live.routes(), s.agents.routes(), s.clouds.routes(), s.previews.routes(),
	} {
		all = append(all, group...)
	}
	return all
}

// Handler returns the complete HTTP handler with middleware applied.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	for _, r := range s.Routes() {
		mustHaveAccess(r)
		var h http.Handler = r.Handler
		if r.Auth != public {
			h = s.requireAuth(h, r.Auth)
		}
		mux.Handle(r.Method+" "+r.Path, h)
	}
	var web http.HandlerFunc
	if s.svc.Web != nil {
		web = staticHandler(s.svc.Web)
	}
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		isRead := r.Method == http.MethodGet || r.Method == http.MethodHead
		if web == nil || !isRead || r.URL.Path == "/v1" || strings.HasPrefix(r.URL.Path, "/v1/") {
			// The catch-all also gets known paths called with the wrong method:
			// answer those with 405 and the methods that do exist.
			if allowed := allowedMethods(mux, r); len(allowed) > 0 {
				w.Header().Set("Allow", strings.Join(allowed, ", "))
				writeError(w, http.StatusMethodNotAllowed, "method_not_allowed",
					"This operation does not exist with this method. Allowed: "+strings.Join(allowed, ", ")+".")
				return
			}
			writeError(w, http.StatusNotFound, "not_found", "There is no API operation at this path. See /v1/openapi.yaml.")
			return
		}
		web(w, r)
	})
	return s.recoverer(s.securityHeaders(s.accessLog(mux)))
}

// ListenAndServe serves until ctx is canceled, then shuts down gracefully.
func (s *Server) ListenAndServe(ctx context.Context) error {
	srv := &http.Server{
		Addr:              s.cfg.Listen,
		Handler:           s.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		// Per-request deadlines: uploads, downloads and event streams extend them
		// with http.ResponseController where they need to.
		ReadTimeout:    60 * time.Second,
		WriteTimeout:   60 * time.Second,
		IdleTimeout:    120 * time.Second,
		MaxHeaderBytes: 64 << 10,
		BaseContext:    func(net.Listener) context.Context { return ctx },
	}
	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServe() }()
	s.log.Info("listening", "addr", s.cfg.Listen, "public_url", s.cfg.PublicURL.String())
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	return srv.Shutdown(shutdownCtx)
}

// clientIP returns the address used for rate limiting.
func (s *Server) clientIP(r *http.Request) string {
	if s.cfg.TrustProxy {
		// The reverse proxy appends the address it saw last; earlier entries are client-supplied.
		if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
			parts := strings.Split(xff, ",")
			return strings.TrimSpace(parts[len(parts)-1])
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// allowedMethods lists the methods that have a route for r's path.
func allowedMethods(mux *http.ServeMux, r *http.Request) []string {
	var out []string
	for _, m := range []string{http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
		probe := r.Clone(r.Context())
		probe.Method = m
		if _, pattern := mux.Handler(probe); pattern != "" && pattern != "/" {
			out = append(out, m)
		}
	}
	return out
}

// mustHaveAccess stops startup on a route that declares no access level.
func mustHaveAccess(r Route) {
	if r.Auth < public || r.Auth > enrolling {
		panic(fmt.Sprintf("route %s %s has no access level", r.Method, r.Path))
	}
}
