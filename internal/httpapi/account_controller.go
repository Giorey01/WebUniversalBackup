package httpapi

import (
	"net/http"
	"time"
)

// accountController manages the signed-in user's own password, sessions and API tokens.
type accountController struct {
	srv      *Server
	accounts AccountService
}

func (c *accountController) routes() []Route {
	return []Route{
		{"PUT", "/v1/me/password", enrolling, c.changePassword},
		{"GET", "/v1/me/sessions", enrolling, c.listSessions},
		{"DELETE", "/v1/me/sessions/{id}", enrolling, c.endSession},
		{"GET", "/v1/me/totp", enrolling, c.totpStatus},
		{"POST", "/v1/me/totp", enrolling, c.beginTOTP},
		{"POST", "/v1/me/totp/confirm", enrolling, c.confirmTOTP},
		{"DELETE", "/v1/me/totp", enrolling, c.disableTOTP},
		{"GET", "/v1/tokens", signedIn, c.listTokens},
		{"POST", "/v1/tokens", signedIn, c.createToken},
		{"DELETE", "/v1/tokens/{id}", signedIn, c.revokeToken},
	}
}

func (c *accountController) changePassword(w http.ResponseWriter, r *http.Request) {
	var req struct {
		CurrentPassword string `json:"current_password"`
		NewPassword     string `json:"new_password"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	err := c.accounts.ChangePassword(r.Context(), principal(r), req.CurrentPassword, req.NewPassword, c.srv.clientIP(r))
	if err != nil {
		c.srv.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (c *accountController) listSessions(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	list, err := c.accounts.ListSessions(r.Context(), p)
	if err != nil {
		c.srv.fail(w, r, err)
		return
	}
	out := make([]sessionJSON, 0, len(list))
	for _, s := range list {
		out = append(out, sessionJSON{ID: s.ID, CreatedAt: s.CreatedAt.Format(time.RFC3339Nano),
			ExpiresAt: timePtr(s.ExpiresAt), LastUsedAt: timePtr(s.LastUsedAt), Current: s.ID == p.Credential.ID})
	}
	writeJSON(w, http.StatusOK, map[string]any{"sessions": out})
}

func (c *accountController) endSession(w http.ResponseWriter, r *http.Request) {
	if err := c.accounts.EndSession(r.Context(), principal(r), r.PathValue("id")); err != nil {
		c.srv.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (c *accountController) listTokens(w http.ResponseWriter, r *http.Request) {
	list, err := c.accounts.ListTokens(r.Context(), principal(r))
	if err != nil {
		c.srv.fail(w, r, err)
		return
	}
	out := make([]tokenJSON, 0, len(list))
	for _, t := range list {
		out = append(out, toTokenJSON(t))
	}
	writeJSON(w, http.StatusOK, map[string]any{"tokens": out})
}

func (c *accountController) createToken(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name          string `json:"name"`
		ExpiresInDays *int   `json:"expires_in_days"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	tok, err := c.accounts.CreateToken(r.Context(), principal(r), req.Name, req.ExpiresInDays)
	if err != nil {
		c.srv.fail(w, r, err)
		return
	}
	out := toTokenJSON(tok.Credential)
	out.Token = tok.Secret
	writeJSON(w, http.StatusCreated, out)
}

func (c *accountController) revokeToken(w http.ResponseWriter, r *http.Request) {
	if err := c.accounts.RevokeToken(r.Context(), principal(r), r.PathValue("id")); err != nil {
		c.srv.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (c *accountController) totpStatus(w http.ResponseWriter, r *http.Request) {
	enabled, left, err := c.accounts.TOTPStatus(r.Context(), principal(r))
	if err != nil {
		c.srv.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"enabled": enabled, "recovery_codes_left": left})
}

func (c *accountController) beginTOTP(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Password string `json:"password"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	setup, err := c.accounts.BeginTOTP(r.Context(), principal(r), req.Password, c.srv.clientIP(r))
	if err != nil {
		c.srv.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"secret": setup.Secret, "otpauth_url": setup.URL})
}

func (c *accountController) confirmTOTP(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Code string `json:"code"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	codes, err := c.accounts.ConfirmTOTP(r.Context(), principal(r), req.Code)
	if err != nil {
		c.srv.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"recovery_codes": codes})
}

func (c *accountController) disableTOTP(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Password     string `json:"password"`
		TOTPCode     string `json:"totp_code"`
		RecoveryCode string `json:"recovery_code"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	err := c.accounts.DisableTOTP(r.Context(), principal(r), req.Password, req.TOTPCode, req.RecoveryCode, c.srv.clientIP(r))
	if err != nil {
		c.srv.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
