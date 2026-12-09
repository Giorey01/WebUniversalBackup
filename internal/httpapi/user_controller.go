package httpapi

import (
	"net/http"

	"github.com/giorey01/webuniversalbackup/internal/service"
)

// userController is user administration, for administrators only.
type userController struct {
	srv      *Server
	accounts UserAdminService
}

func (c *userController) routes() []Route {
	return []Route{
		{"GET", "/v1/users", adminOnly, c.list},
		{"POST", "/v1/users", adminOnly, c.create},
		{"PATCH", "/v1/users/{id}", adminOnly, c.update},
		{"DELETE", "/v1/users/{id}", adminOnly, c.delete},
	}
}

func (c *userController) list(w http.ResponseWriter, r *http.Request) {
	users, err := c.accounts.ListUsers(r.Context(), principal(r))
	if err != nil {
		c.srv.fail(w, r, err)
		return
	}
	out := make([]userJSON, 0, len(users))
	for _, u := range users {
		out = append(out, toUserJSON(u))
	}
	writeJSON(w, http.StatusOK, map[string]any{"users": out})
}

func (c *userController) create(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Email    string `json:"email"`
		Password string `json:"password"`
		IsAdmin  bool   `json:"is_admin"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	p := principal(r)
	u, err := c.accounts.CreateUser(r.Context(), p, service.CreateUserInput{
		Email: req.Email, Password: req.Password, IsAdmin: req.IsAdmin,
	})
	if err != nil {
		c.srv.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, toUserJSON(u))
}

func (c *userController) update(w http.ResponseWriter, r *http.Request) {
	var req struct {
		IsAdmin   *bool   `json:"is_admin"`
		Disabled  *bool   `json:"disabled"`
		Password  *string `json:"password"`
		ResetTOTP bool    `json:"reset_totp"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	u, err := c.accounts.UpdateUser(r.Context(), principal(r), r.PathValue("id"), service.UpdateUserInput{
		IsAdmin: req.IsAdmin, Disabled: req.Disabled, Password: req.Password, ResetTOTP: req.ResetTOTP,
	})
	if err != nil {
		c.srv.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toUserJSON(u))
}

func (c *userController) delete(w http.ResponseWriter, r *http.Request) {
	if err := c.accounts.DeleteUser(r.Context(), principal(r), r.PathValue("id")); err != nil {
		c.srv.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
