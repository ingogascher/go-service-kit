// Package usermanagement lets an admin list users, create them (name, role, start password), change their role,
// deactivate and reactivate them, reset their password and delete them. The last active admin can neither be deactivated
// or deleted nor lose the admin role. A password an admin sets is a start password: the user has to change it. Deactivating and resetting the password end every session of the user.
package usermanagement

import (
	"errors"
	"log/slog"
	"net/http"

	"github.com/ingogascher/go-service-kit/jsonhttp"
	"github.com/ingogascher/go-service-kit/observability"
	"github.com/ingogascher/go-service-kit/tokencheck"

	"github.com/ingogascher/go-service-kit/auth/internal/shared/passwords"
	"github.com/ingogascher/go-service-kit/auth/internal/shared/users"
	"github.com/ingogascher/go-service-kit/auth/internal/shared/web"
)

// Events of the user management in the log.
const (
	EventCreated       = "auth.user_created"
	EventRoleChanged   = "auth.user_role_changed"
	EventDeactivated   = "auth.user_deactivated"
	EventReactivated   = "auth.user_reactivated"
	EventDeleted       = "auth.user_deleted"
	EventPasswordReset = "auth.user_password_reset" //nolint:gosec // G101: an event name, no credential
)

// Handlers answer the routes of the user management (behind tokencheck.RequireRoles for admin).
type Handlers struct {
	Users  *users.Store
	Hasher passwords.Hasher
	Logger *slog.Logger
	// Roles is the role set of the project; a role outside is invalid_role.
	Roles []tokencheck.Role
	// Rule is the password rule of the project (nil: none).
	Rule passwords.Rule
}

// List answers GET /auth/users.
func (h *Handlers) List(w http.ResponseWriter, r *http.Request) {
	all, err := h.Users.List(r.Context())
	if err != nil {
		h.unavailable(w, r, err)
		return
	}
	out := make([]web.User, 0, len(all))
	for _, u := range all {
		out = append(out, web.UserOf(u))
	}
	jsonhttp.Write(w, http.StatusOK, map[string][]web.User{"users": out})
}

type createRequest struct {
	Name     string `json:"name"`
	Role     string `json:"role"`
	Password string `json:"password"`
}

// Create answers POST /auth/users.
func (h *Handlers) Create(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	admin, _ := tokencheck.IdentityFrom(ctx)
	var req createRequest
	if err := web.Decode(r, &req); err != nil {
		jsonhttp.Error(w, http.StatusBadRequest, "invalid_request")
		return
	}
	role, ok := h.role(req.Role)
	reason := ""
	switch {
	case users.CheckName(req.Name) != nil:
		reason = "invalid_name"
	case !ok:
		reason = "invalid_role"
	}
	if reason == "" {
		reason = passwords.Violation(h.Rule, req.Name, req.Password)
	}
	if reason != "" {
		web.Event(ctx, h.Logger, EventCreated, admin.UserID, web.ResultRejected, slog.String("reason", reason))
		jsonhttp.ErrorWithReason(w, http.StatusUnprocessableEntity, "invalid_user", reason)
		return
	}
	hash, err := h.Hasher.Hash(req.Password)
	if err != nil {
		h.unavailable(w, r, err)
		return
	}
	created, err := h.Users.Create(ctx, req.Name, role, hash)
	if errors.Is(err, users.ErrNameTaken) {
		web.Event(ctx, h.Logger, EventCreated, admin.UserID, web.ResultRejected, slog.String("reason", "name_taken"))
		jsonhttp.Error(w, http.StatusConflict, "name_taken")
		return
	}
	if err != nil {
		h.unavailable(w, r, err)
		return
	}
	web.Event(ctx, h.Logger, EventCreated, admin.UserID, web.ResultSuccess, slog.String("target_user_id", created.ID))
	jsonhttp.Write(w, http.StatusCreated, web.UserOf(created))
}

// ChangeRole answers POST /auth/users/{id}/role.
func (h *Handlers) ChangeRole(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Role string `json:"role"`
	}
	if err := web.Decode(r, &req); err != nil {
		jsonhttp.Error(w, http.StatusBadRequest, "invalid_request")
		return
	}
	role, ok := h.role(req.Role)
	if !ok {
		h.reject(w, r, EventRoleChanged, http.StatusUnprocessableEntity, "invalid_user", "invalid_role")
		return
	}
	u, changed, err := h.Users.SetRole(r.Context(), r.PathValue("id"), role)
	h.answerChange(w, r, EventRoleChanged, u, changed, err)
}

// Deactivate answers POST /auth/users/{id}/deactivate.
func (h *Handlers) Deactivate(w http.ResponseWriter, r *http.Request) {
	u, changed, err := h.Users.SetActive(r.Context(), r.PathValue("id"), false)
	h.answerChange(w, r, EventDeactivated, u, changed, err)
}

// Reactivate answers POST /auth/users/{id}/reactivate.
func (h *Handlers) Reactivate(w http.ResponseWriter, r *http.Request) {
	u, changed, err := h.Users.SetActive(r.Context(), r.PathValue("id"), true)
	h.answerChange(w, r, EventReactivated, u, changed, err)
}

// Delete answers DELETE /auth/users/{id}.
func (h *Handlers) Delete(w http.ResponseWriter, r *http.Request) {
	id, _ := users.CanonicalID(r.PathValue("id"))
	if err := h.Users.Delete(r.Context(), id); err != nil {
		h.fail(w, r, EventDeleted, err)
		return
	}
	h.logSuccess(r, EventDeleted, id)
	w.WriteHeader(http.StatusNoContent)
}

// ResetPassword answers POST /auth/users/{id}/password.
func (h *Handlers) ResetPassword(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var req struct {
		Password string `json:"password"`
	}
	if err := web.Decode(r, &req); err != nil {
		jsonhttp.Error(w, http.StatusBadRequest, "invalid_request")
		return
	}
	target, err := h.Users.ByID(ctx, r.PathValue("id"))
	if err != nil {
		h.answer(w, r, EventPasswordReset, target, err)
		return
	}
	if reason := passwords.Violation(h.Rule, target.Name, req.Password); reason != "" {
		h.reject(w, r, EventPasswordReset, http.StatusUnprocessableEntity, "invalid_password", reason)
		return
	}
	hash, err := h.Hasher.Hash(req.Password)
	if err != nil {
		h.unavailable(w, r, err)
		return
	}
	u, err := h.Users.SetStartPassword(ctx, target.ID, hash)
	h.answer(w, r, EventPasswordReset, u, err)
}

// answerChange is answer for a change that may find nothing to change: a call without change answers 200 with the
// user and writes no log line.
func (h *Handlers) answerChange(w http.ResponseWriter, r *http.Request, event string, u users.User, changed bool, err error) {
	if err == nil && !changed {
		jsonhttp.Write(w, http.StatusOK, web.UserOf(u))
		return
	}
	h.answer(w, r, event, u, err)
}

// answer writes the result of a change of the user in the path and logs it.
func (h *Handlers) answer(w http.ResponseWriter, r *http.Request, event string, u users.User, err error) {
	if err != nil {
		h.fail(w, r, event, err)
		return
	}
	h.logSuccess(r, event, u.ID)
	jsonhttp.Write(w, http.StatusOK, web.UserOf(u))
}

// logSuccess logs that the admin changed the user with the ID.
func (h *Handlers) logSuccess(r *http.Request, event, id string) {
	admin, _ := tokencheck.IdentityFrom(r.Context())
	web.Event(r.Context(), h.Logger, event, admin.UserID, web.ResultSuccess, slog.String("target_user_id", id))
}

// fail answers a change of the user in the path that did not happen.
func (h *Handlers) fail(w http.ResponseWriter, r *http.Request, event string, err error) {
	ctx := r.Context()
	admin, _ := tokencheck.IdentityFrom(ctx)
	switch {
	case errors.Is(err, users.ErrNotFound):
		jsonhttp.Error(w, http.StatusNotFound, "not_found")
	case errors.Is(err, users.ErrLastAdmin):
		web.Event(ctx, h.Logger, event, admin.UserID, web.ResultRejected, slog.String("target_user_id", r.PathValue("id")), slog.String("reason", "last_admin"))
		jsonhttp.Error(w, http.StatusConflict, "last_admin")
	default:
		h.unavailable(w, r, err)
	}
}

func (h *Handlers) reject(w http.ResponseWriter, r *http.Request, event string, status int, code, reason string) {
	admin, _ := tokencheck.IdentityFrom(r.Context())
	web.Event(r.Context(), h.Logger, event, admin.UserID, web.ResultRejected, slog.String("target_user_id", r.PathValue("id")), slog.String("reason", reason))
	jsonhttp.ErrorWithReason(w, status, code, reason)
}

func (h *Handlers) unavailable(w http.ResponseWriter, r *http.Request, err error) {
	observability.Error(r.Context(), h.Logger, "user management failed", err)
	if errors.Is(err, users.ErrHook) {
		jsonhttp.Error(w, http.StatusInternalServerError, "internal_error")
		return
	}
	jsonhttp.Error(w, http.StatusServiceUnavailable, "unavailable")
}

// role is the role named s, false if it is not in the role set of the project.
func (h *Handlers) role(s string) (tokencheck.Role, bool) {
	r := tokencheck.Role(s)
	return r, tokencheck.InSet(r, h.Roles)
}
