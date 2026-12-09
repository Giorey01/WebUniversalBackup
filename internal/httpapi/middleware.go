package httpapi

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/giorey01/webuniversalbackup/internal/store"
)

const sessionCookie = "wub_session"

type ctxKey int

const (
	userKey ctxKey = iota
	credentialKey
)

func userFrom(ctx context.Context) store.User { return ctx.Value(userKey).(store.User) }

func credentialFrom(ctx context.Context) store.Credential {
	return ctx.Value(credentialKey).(store.Credential)
}

func isSafeMethod(m string) bool {
	return m == http.MethodGet || m == http.MethodHead || m == http.MethodOptions
}

func (s *Server) requireAuth(next http.Handler, admin bool) http.Handler {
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
		cred, user, err := s.store.Authenticate(r.Context(), secret)
		if errors.Is(err, store.ErrNotFound) {
			if viaCookie {
				http.SetCookie(w, s.expiredCookie())
			}
			writeError(w, http.StatusUnauthorized, "unauthorized", "The token is invalid or has expired. Sign in again.")
			return
		}
		if err != nil {
			s.internalError(w, r, err)
			return
		}
		if admin && !user.IsAdmin {
			writeError(w, http.StatusForbidden, "forbidden", "Only administrators can do this.")
			return
		}
		ctx := context.WithValue(r.Context(), userKey, user)
		ctx = context.WithValue(ctx, credentialKey, cred)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (s *Server) securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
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
