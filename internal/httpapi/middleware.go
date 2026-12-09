package httpapi

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/giorey01/webuniversalbackup/internal/domain"
)

const sessionCookie = "wub_session"

type ctxKey int

const principalKey ctxKey = iota

// principal returns who made the request. Only call it behind requireAuth.
func principal(r *http.Request) domain.Principal {
	return r.Context().Value(principalKey).(domain.Principal)
}

func isSafeMethod(m string) bool {
	return m == http.MethodGet || m == http.MethodHead || m == http.MethodOptions
}

func (s *Server) requireAuth(next http.Handler, level access) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		secret, viaCookie := "", false
		if h := r.Header.Get("Authorization"); h != "" {
			scheme, token, ok := strings.Cut(h, " ")
			if !ok || !strings.EqualFold(scheme, "Bearer") || token == "" {
				writeError(w, http.StatusUnauthorized, "unauthorized", "Use the header Authorization: Bearer <token>.")
				return
			}
			secret = token
		} else if c, err := r.Cookie(sessionCookie); err == nil && c.Value != "" {
			secret, viaCookie = c.Value, true
		}
		if secret == "" {
			writeError(w, http.StatusUnauthorized, "unauthorized", "Sign in with POST /v1/auth/login, then send the token as a Bearer token.")
			return
		}
		// Cookies are sent by the browser automatically, so a request that changes
		// state must prove it comes from our own pages.
		if viaCookie && !isSafeMethod(r.Method) && r.Header.Get("Origin") != s.cfg.Origin() {
			writeError(w, http.StatusForbidden, "bad_origin", "Requests authenticated by cookie must come from "+s.cfg.Origin()+".")
			return
		}
		p, err := s.svc.Accounts.Authenticate(r.Context(), secret)
		if err != nil {
			if e, ok := domain.AsError(err); ok && e.Kind == domain.KindUnauthenticated && viaCookie {
				http.SetCookie(w, s.expiredCookie())
			}
			s.fail(w, r, err)
			return
		}
		if s.cfg.RequireMFA && !p.User.TOTPEnabled && level != enrolling {
			writeError(w, http.StatusForbidden, "mfa_enrollment_required",
				"This server requires two-factor authentication. Turn it on with POST /v1/me/totp first.")
			return
		}
		if level == adminOnly && !p.User.IsAdmin {
			writeError(w, http.StatusForbidden, "forbidden", "Only administrators can do this.")
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), principalKey, p)))
	})
}

func (s *Server) securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		// same-origin, not no-referrer: with no-referrer browsers send "Origin: null"
		// on form posts (the selection download), which the origin check refuses.
		// Nothing is ever sent to other sites either way.
		h.Set("Referrer-Policy", "same-origin")
		h.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
		h.Set("Cache-Control", "no-store")
		if s.cfg.SecureCookies() {
			h.Set("Strict-Transport-Security", "max-age=31536000")
		}
		next.ServeHTTP(w, r)
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

func (r *statusRecorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

// accessLog logs method, path and status. It never logs headers or bodies, which carry secrets.
func (s *Server) accessLog(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		s.log.Debug("request", "method", r.Method, "path", r.URL.Path, "status", rec.status,
			"duration_ms", time.Since(start).Milliseconds())
	})
}

func (s *Server) recoverer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if v := recover(); v != nil {
				if v == http.ErrAbortHandler {
					panic(v)
				}
				s.log.Error("panic in handler", "path", r.URL.Path, "panic", v)
				writeError(w, http.StatusInternalServerError, "internal", "Internal error.")
			}
		}()
		next.ServeHTTP(w, r)
	})
}
