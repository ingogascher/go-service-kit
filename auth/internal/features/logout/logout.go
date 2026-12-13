// Package logout ends the session of the token (also an expired one) and clears the cookie. Every logout gets the
// same answer; a token that is not signed by a key of the service ends nothing. If the session cannot be ended
// (database unreachable), the answer is 503 and the cookie stays: the client must not believe it is signed out.
package logout

import (
	"errors"
	"log/slog"
	"net/http"

	"github.com/ingogascher/go-service-kit/jsonhttp"
	"github.com/ingogascher/go-service-kit/observability"
	"github.com/ingogascher/go-service-kit/tokencheck"

	"github.com/ingogascher/go-service-kit/auth/internal/shared/users"
	"github.com/ingogascher/go-service-kit/auth/internal/shared/web"
)

// Handler answers POST /auth/logout with 204.
type Handler struct {
	Users    *users.Store
	Verifier *tokencheck.Verifier
	Cookies  tokencheck.Cookies
	Logger   *slog.Logger
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if raw, err := tokencheck.TokenFromRequest(r); err == nil {
		id, err := h.Verifier.Verify(ctx, raw)
		if err == nil || errors.Is(err, tokencheck.ErrExpired) {
			if err := h.Users.EndSession(ctx, id.SessionID, id.UserID); err != nil {
				observability.Error(ctx, h.Logger, "logout failed", err)
				jsonhttp.Error(w, http.StatusServiceUnavailable, "unavailable")
				return
			}
			web.Event(ctx, h.Logger, "auth.logout", id.UserID, web.ResultSuccess)
		}
	}
	h.Cookies.Clear(w)
	w.WriteHeader(http.StatusNoContent)
}
