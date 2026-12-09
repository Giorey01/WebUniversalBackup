package httpapi

import (
	"net/http"
	"time"

	"github.com/giorey01/webuniversalbackup/internal/service"
)

// authController signs users in and out.
type authController struct {
	srv      *Server
	accounts AccountService
}

func (c *authController) routes() []Route {
	return []Route{
		{"GET", "/v1/setup", public, c.setupStatus},
		{"POST", "/v1/setup", public, c.setup},
		{"POST", "/v1/auth/login", public, c.login},
		{"POST", "/v1/auth/logout", enrolling, c.logout},
		{"GET", "/v1/me", enrolling, c.me},
	}
}

func (c *authController) login(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Email        string `json:"email"`
		Password     string `json:"password"`
		TOTPCode     string `json:"totp_code"`
		RecoveryCode string `json:"recovery_code"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	res, err := c.accounts.Login(r.Context(), service.LoginInput{
		Email: req.Email, Password: req.Password, ClientIP: c.srv.clientIP(r),
		TOTPCode: req.TOTPCode, RecoveryCode: req.RecoveryCode,
	})
	if err != nil {
		c.srv.fail(w, r, err)
		return
	}
	c.signedIn(w, res)
}

func (c *authController) setupStatus(w http.ResponseWriter, r *http.Request) {
	needed, err := c.accounts.NeedsSetup(r.Context())
	if err != nil {
		c.srv.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"needs_setup": needed})
}

func (c *authController) setup(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	res, err := c.accounts.Setup(r.Context(), req.Email, req.Password)
	if err != nil {
		c.srv.fail(w, r, err)
		return
	}
	c.signedIn(w, res)
}

// signedIn sets the session cookie and answers with the session token and user.
func (c *authController) signedIn(w http.ResponseWriter, res service.LoginResult) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    res.Token,
		Path:     "/",
		Expires:  res.ExpiresAt,
		HttpOnly: true,
		Secure:   c.srv.cfg.SecureCookies(),
		SameSite: http.SameSiteStrictMode,
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"token":      res.Token,
		"expires_at": res.ExpiresAt.Format(time.RFC3339Nano),
		"user":       toUserJSON(res.User),
	})
}

func (c *authController) logout(w http.ResponseWriter, r *http.Request) {
	if err := c.accounts.Logout(r.Context(), principal(r)); err != nil {
		c.srv.fail(w, r, err)
		return
	}
	http.SetCookie(w, c.srv.expiredCookie())
	w.WriteHeader(http.StatusNoContent)
}

func (c *authController) me(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, toUserJSON(principal(r).User))
}

func (s *Server) expiredCookie() *http.Cookie {
	return &http.Cookie{Name: sessionCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true,
		Secure: s.cfg.SecureCookies(), SameSite: http.SameSiteStrictMode}
}
