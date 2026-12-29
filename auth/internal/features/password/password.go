// Package password lets a signed-in user change the own password with the current one. Afterwards every other session
// of the user is ended; the own one stays, and a start password counts as changed. A wrong current password counts for the login brake.
package password

import (
	"errors"
	"log/slog"
	"net/http"

	"github.com/ingogascher/go-service-kit/clientaddr"
	"github.com/ingogascher/go-service-kit/jsonhttp"
	"github.com/ingogascher/go-service-kit/observability"
	"github.com/ingogascher/go-service-kit/tokencheck"

	"github.com/ingogascher/go-service-kit/auth/internal/shared/passwords"
	"github.com/ingogascher/go-service-kit/auth/internal/shared/throttle"
	"github.com/ingogascher/go-service-kit/auth/internal/shared/users"
	"github.com/ingogascher/go-service-kit/auth/internal/shared/web"
)

// Event is the name of the password change event in the log.
const Event = "auth.password_changed"

// reasonEqualsCurrent: the new password is the current one.
const reasonEqualsCurrent = "equals_current"

// Handler answers POST /auth/password (behind tokencheck.RequireRoles).
type Handler struct {
	Users   *users.Store
	Hasher  passwords.Hasher
	Brake   *throttle.Limiter
	Clients clientaddr.Resolver
	Logger  *slog.Logger
	// Rule is the password rule of the project (nil: none).
	Rule passwords.Rule
}

type request struct {
	Current string `json:"current_password"`
	New     string `json:"new_password"`
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, _ := tokencheck.IdentityFrom(ctx)
	var req request
	if err := web.Decode(r, &req); err != nil || req.Current == "" || req.New == "" {
		jsonhttp.Error(w, http.StatusBadRequest, "invalid_request")
		return
	}
	user, err := h.Users.ByID(ctx, id.UserID)
	if errors.Is(err, users.ErrNotFound) {
		jsonhttp.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	if err != nil {
		observability.Error(ctx, h.Logger, "password change failed", err)
		jsonhttp.Error(w, http.StatusServiceUnavailable, "unavailable")
		return
	}
	addr := h.Clients.ClientAddress(r)
	if !h.Brake.Allowed(user.Name, addr) {
		web.Event(ctx, h.Logger, Event, user.ID, web.ResultLocked)
		web.RetryAfter(w, h.Brake.RetryAfter(user.Name, addr))
		jsonhttp.Error(w, http.StatusTooManyRequests, "too_many_attempts")
		return
	}
	if ok, err := h.Hasher.Verify(req.Current, user.PasswordHash); err != nil || !ok {
		h.Brake.Failure(user.Name, addr)
		web.Event(ctx, h.Logger, Event, user.ID, web.ResultFailure)
		jsonhttp.Error(w, http.StatusUnauthorized, "invalid_credentials")
		return
	}
	if reason := h.violation(user.Name, req); reason != "" {
		web.Event(ctx, h.Logger, Event, user.ID, web.ResultRejected, slog.String("reason", reason))
		jsonhttp.ErrorWithReason(w, http.StatusUnprocessableEntity, "invalid_user", reason)
		return
	}
	hash, err := h.Hasher.Hash(req.New)
	if err == nil {
		user, err = h.Users.ChangePassword(ctx, user.ID, user.PasswordHash, hash, id.SessionID)
	}
	if errors.Is(err, users.ErrNotFound) { // deleted since it was read above
		jsonhttp.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	if errors.Is(err, users.ErrPasswordChanged) {
		web.Event(ctx, h.Logger, Event, id.UserID, web.ResultFailure)
		jsonhttp.Error(w, http.StatusUnauthorized, "invalid_credentials")
		return
	}
	if err != nil {
		observability.Error(ctx, h.Logger, "password change failed", err)
		jsonhttp.Error(w, http.StatusServiceUnavailable, "unavailable")
		return
	}
	h.Brake.Success(user.Name, addr)
	web.Event(ctx, h.Logger, Event, user.ID, web.ResultSuccess)
	jsonhttp.Write(w, http.StatusOK, web.IdentityOf(user))
}

// violation is the reason why the new password is refused, "" if it is valid. The current one was verified before.
func (h *Handler) violation(name string, req request) string {
	reason := passwords.Violation(h.Rule, name, req.New)
	if reason == "" && req.New == req.Current {
		return reasonEqualsCurrent
	}
	return reason
}
