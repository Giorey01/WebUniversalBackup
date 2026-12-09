package httpapi

import (
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/mail"
	"strings"
	"time"

	"github.com/giorey01/webuniversalbackup/api"
	"github.com/giorey01/webuniversalbackup/internal/auth"
	"github.com/giorey01/webuniversalbackup/internal/store"
)

type userJSON struct {
	ID        string `json:"id"`
	Email     string `json:"email"`
	IsAdmin   bool   `json:"is_admin"`
	CreatedAt string `json:"created_at"`
}

func toUserJSON(u store.User) userJSON {
	return userJSON{ID: u.ID, Email: u.Email, IsAdmin: u.IsAdmin, CreatedAt: u.CreatedAt.Format(time.RFC3339Nano)}
}

func (s *Server) getHealth(w http.ResponseWriter, r *http.Request) {
	if err := s.store.Ping(r.Context()); err != nil {
		writeError(w, http.StatusServiceUnavailable, "unavailable", "The database does not answer.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok", "version": s.version})
}

func (s *Server) getOpenAPI(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/yaml")
	w.Header().Set("Cache-Control", "public, max-age=300")
	_, _ = w.Write(api.OpenAPI)
}

// NormalizeEmail validates an address and returns it in a canonical form.
func NormalizeEmail(raw string) (string, error) {
	addr, err := mail.ParseAddress(strings.TrimSpace(raw))
	if err != nil || addr.Name != "" || len(addr.Address) > 254 {
		return "", errors.New("enter a valid email address, such as name@example.com")
	}
	return strings.ToLower(addr.Address), nil
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	email, err := NormalizeEmail(req.Email)
	if err != nil || req.Password == "" || len(req.Password) > 4*auth.MaxPasswordLength {
		writeError(w, http.StatusBadRequest, "invalid_request", "Send an email address and a password.")
		return
	}

	ip := s.clientIP(r)
	for _, key := range []string{"ip:" + ip, "acct:" + email} {
		if ok, wait := s.limiter.Allowed(key); !ok {
			w.Header().Set("Retry-After", fmt.Sprint(int(math.Ceil(wait.Seconds()))))
			writeError(w, http.StatusTooManyRequests, "too_many_attempts",
				fmt.Sprintf("Too many failed sign-ins. Try again in %d minutes.", int(math.Ceil(wait.Minutes()))))
			return
		}
	}

	user, err := s.store.UserByEmail(r.Context(), email)
	if errors.Is(err, store.ErrNotFound) {
		auth.BurnTime(req.Password)
	} else if err != nil {
		s.internalError(w, r, err)
		return
	}
	ok := false
	if err == nil {
		ok, err = auth.VerifyPassword(req.Password, user.PasswordHash)
		if err != nil {
			s.internalError(w, r, err)
			return
		}
	}
	if !ok {
		s.limiter.Fail("ip:" + ip)
		s.limiter.Fail("acct:" + email)
		s.log.Info("failed sign-in", "ip", ip)
		writeError(w, http.StatusUnauthorized, "invalid_credentials", "The email or password is wrong.")
		return
	}
	s.limiter.Reset("acct:" + email)

	secret := auth.NewSecret("wubs_")
	expires := time.Now().Add(s.cfg.SessionTTL).UTC()
	if _, err := s.store.CreateCredential(r.Context(), user.ID, store.KindSession, "", secret, &expires); err != nil {
		s.internalError(w, r, err)
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    secret,
		Path:     "/",
		Expires:  expires,
		HttpOnly: true,
		Secure:   s.cfg.SecureCookies(),
		SameSite: http.SameSiteStrictMode,
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"token":      secret,
		"expires_at": expires.Format(time.RFC3339Nano),
		"user":       toUserJSON(user),
	})
}

func (s *Server) expiredCookie() *http.Cookie {
	return &http.Cookie{Name: sessionCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true,
		Secure: s.cfg.SecureCookies(), SameSite: http.SameSiteStrictMode}
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	cred := credentialFrom(r.Context())
	if cred.Kind == store.KindSession {
		if err := s.store.DeleteCredential(r.Context(), cred.UserID, cred.ID); err != nil && !errors.Is(err, store.ErrNotFound) {
			s.internalError(w, r, err)
			return
		}
	}
	http.SetCookie(w, s.expiredCookie())
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) getMe(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, toUserJSON(userFrom(r.Context())))
}

type tokenJSON struct {
	ID         string  `json:"id"`
	Name       string  `json:"name"`
	CreatedAt  string  `json:"created_at"`
	ExpiresAt  *string `json:"expires_at,omitempty"`
	LastUsedAt *string `json:"last_used_at,omitempty"`
	Token      string  `json:"token,omitempty"`
}

func toTokenJSON(c store.Credential) tokenJSON {
	return tokenJSON{ID: c.ID, Name: c.Name, CreatedAt: c.CreatedAt.Format(time.RFC3339Nano),
		ExpiresAt: timePtr(c.ExpiresAt), LastUsedAt: timePtr(c.LastUsedAt)}
}

func (s *Server) listTokens(w http.ResponseWriter, r *http.Request) {
	creds, err := s.store.ListCredentials(r.Context(), userFrom(r.Context()).ID, store.KindAPIToken)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	out := make([]tokenJSON, 0, len(creds))
	for _, c := range creds {
		out = append(out, toTokenJSON(c))
	}
	writeJSON(w, http.StatusOK, map[string]any{"tokens": out})
}

func (s *Server) createToken(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name          string `json:"name"`
		ExpiresInDays *int   `json:"expires_in_days"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" || len(req.Name) > 100 {
		writeError(w, http.StatusBadRequest, "invalid_request", "Give the token a name of 1 to 100 characters, such as \"laptop agent\".")
		return
	}
	var expires *time.Time
	if req.ExpiresInDays != nil {
		if *req.ExpiresInDays < 1 || *req.ExpiresInDays > 3650 {
			writeError(w, http.StatusBadRequest, "invalid_request", "expires_in_days must be between 1 and 3650.")
			return
		}
		t := time.Now().AddDate(0, 0, *req.ExpiresInDays).UTC()
		expires = &t
	}
	secret := auth.NewSecret("wubt_")
	cred, err := s.store.CreateCredential(r.Context(), userFrom(r.Context()).ID, store.KindAPIToken, req.Name, secret, expires)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	out := toTokenJSON(cred)
	out.Token = secret
	writeJSON(w, http.StatusCreated, out)
}

func (s *Server) deleteToken(w http.ResponseWriter, r *http.Request) {
	user := userFrom(r.Context())
	id := r.PathValue("id")
	// Only API tokens are managed here; sessions end with logout.
	creds, err := s.store.ListCredentials(r.Context(), user.ID, store.KindAPIToken)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	found := false
	for _, c := range creds {
		if c.ID == id {
			found = true
		}
	}
	if !found {
		writeError(w, http.StatusNotFound, "not_found", "You have no API token with this id.")
		return
	}
	if err := s.store.DeleteCredential(r.Context(), user.ID, id); err != nil {
		s.internalError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) listUsers(w http.ResponseWriter, r *http.Request) {
	users, err := s.store.ListUsers(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	out := make([]userJSON, 0, len(users))
	for _, u := range users {
		out = append(out, toUserJSON(u))
	}
	writeJSON(w, http.StatusOK, map[string]any{"users": out})
}

func (s *Server) createUser(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Email    string `json:"email"`
		Password string `json:"password"`
		IsAdmin  bool   `json:"is_admin"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	email, err := NormalizeEmail(req.Email)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "Enter a valid email address, such as name@example.com.")
		return
	}
	if err := auth.ValidatePassword(req.Password); err != nil {
		writeError(w, http.StatusBadRequest, "weak_password", fmt.Sprintf("The password must be %d to %d characters long.", auth.MinPasswordLength, auth.MaxPasswordLength))
		return
	}
	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	u, err := s.store.CreateUser(r.Context(), email, hash, req.IsAdmin)
	if errors.Is(err, store.ErrConflict) {
		writeError(w, http.StatusConflict, "email_taken", "A user with this email already exists.")
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	s.log.Info("user created", "user_id", u.ID, "by", userFrom(r.Context()).ID)
	writeJSON(w, http.StatusCreated, toUserJSON(u))
}
