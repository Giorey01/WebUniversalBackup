// Package httpapi implements the HTTP API described in api/openapi.yaml.
package httpapi

import (
	"context"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/giorey01/webuniversalbackup/internal/auth"
	"github.com/giorey01/webuniversalbackup/internal/config"
	"github.com/giorey01/webuniversalbackup/internal/jobs"
	"github.com/giorey01/webuniversalbackup/internal/store"
)

type Server struct {
	cfg     config.Config
	store   *store.Store
	jobs    *jobs.Manager
	log     *slog.Logger
	limiter *auth.LoginLimiter
	version string
}

func New(cfg config.Config, st *store.Store, jm *jobs.Manager, log *slog.Logger, version string) *Server {
	return &Server{
		cfg:     cfg,
		store:   st,
		jobs:    jm,
		log:     log,
		limiter: auth.NewLoginLimiter(cfg.MaxLoginFails, 15*time.Minute),
		version: version,
	}
}

// Route is one operation of the API. The list must match api/openapi.yaml;
// TestRoutesMatchContract enforces it.
type Route struct {
	Method  string
	Path    string
	Auth    access
	Handler func(http.ResponseWriter, *http.Request)
}

type access int

const (
	public access = iota
	signedIn
	adminOnly
)

func (s *Server) Routes() []Route {
	return []Route{
		{"GET", "/v1/health", public, s.getHealth},
		{"GET", "/v1/openapi.yaml", public, s.getOpenAPI},
		{"POST", "/v1/auth/login", public, s.login},
		{"POST", "/v1/auth/logout", signedIn, s.logout},
		{"GET", "/v1/me", signedIn, s.getMe},
		{"GET", "/v1/tokens", signedIn, s.listTokens},
		{"POST", "/v1/tokens", signedIn, s.createToken},
		{"DELETE", "/v1/tokens/{id}", signedIn, s.deleteToken},
		{"GET", "/v1/users", adminOnly, s.listUsers},
		{"POST", "/v1/users", adminOnly, s.createUser},
		{"GET", "/v1/jobs", signedIn, s.listJobs},
		{"POST", "/v1/jobs", signedIn, s.createJob},
		{"GET", "/v1/jobs/{id}", signedIn, s.getJob},
		{"POST", "/v1/jobs/{id}/cancel", signedIn, s.cancelJob},
		{"GET", "/v1/jobs/{id}/events", signedIn, s.followJob},
	}
}

// Handler returns the complete HTTP handler with middleware applied.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	for _, r := range s.Routes() {
		h := http.HandlerFunc(r.Handler)
		var wrapped http.Handler = h
		switch r.Auth {
		case signedIn:
			wrapped = s.requireAuth(h, false)
		case adminOnly:
			wrapped = s.requireAuth(h, true)
		}
		mux.Handle(r.Method+" "+r.Path, wrapped)
	}
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "not_found", "There is no API operation at this path. See /v1/openapi.yaml.")
	})
	return s.recoverer(s.securityHeaders(s.accessLog(mux)))
}

// ListenAndServe serves until ctx is canceled, then shuts down gracefully.
func (s *Server) ListenAndServe(ctx context.Context) error {
	srv := &http.Server{
		Addr:              s.cfg.Listen,
		Handler:           s.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       60 * time.Second,
		WriteTimeout:      60 * time.Second, // event streams lift this per request
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    64 << 10,
		BaseContext:       func(net.Listener) context.Context { return ctx },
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

// RunJanitor periodically removes expired sessions and stale rate-limit entries.
func (s *Server) RunJanitor(ctx context.Context) {
	t := time.NewTicker(10 * time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.limiter.Sweep()
			if err := s.store.DeleteExpiredCredentials(ctx); err != nil && ctx.Err() == nil {
				s.log.Error("delete expired credentials", "err", err)
			}
		}
	}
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
