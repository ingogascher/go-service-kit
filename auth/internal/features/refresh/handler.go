package refresh

import (
	"errors"
	"log/slog"
	"net/http"

	"github.com/ingogascher/go-service-kit/jsonhttp"
	"github.com/ingogascher/go-service-kit/observability"
	"github.com/ingogascher/go-service-kit/tokencheck"
)

// Handler answers POST /auth/refresh: a new token in the cookie, even if the old one is still valid. A refused token
// is cleared from the cookie; if the database fails, the cookie stays.
type Handler struct {
	Service *Service
	Cookies tokencheck.Cookies
	Logger  *slog.Logger
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	raw, err := tokencheck.TokenFromRequest(r)
	if err != nil {
		h.Cookies.Clear(w)
		jsonhttp.Error(w, http.StatusUnauthorized, "invalid_token")
		return
	}
	result, err := h.Service.Refresh(r.Context(), raw)
	switch {
	case errors.Is(err, ErrRejected):
		h.Cookies.Clear(w)
		jsonhttp.Error(w, http.StatusUnauthorized, "invalid_token")
		return
	case err != nil:
		observability.Error(r.Context(), h.Logger, "refresh failed", err)
		jsonhttp.Error(w, http.StatusServiceUnavailable, "unavailable")
		return
	}
	h.Cookies.Set(w, result.Token, result.ExpiresAt)
	id := result.Identity
	jsonhttp.Write(w, http.StatusOK, id.Body())
}
