package refresh

import (
	"errors"
	"log/slog"
	"net/http"

	"github.com/ingogascher/go-service-kit/jsonhttp"
	"github.com/ingogascher/go-service-kit/observability"
	"github.com/ingogascher/go-service-kit/tokencheck"
)

// Handler answers POST /auth/refresh: a new token in the answer, even if the old one is still valid. A refused token
// is 401; if the database fails, 503.
type Handler struct {
	Service *Service
	Logger  *slog.Logger
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	raw, err := tokencheck.TokenFromRequest(r)
	if err != nil {
		jsonhttp.Error(w, http.StatusUnauthorized, "invalid_token")
		return
	}
	result, err := h.Service.Refresh(r.Context(), raw)
	switch {
	case errors.Is(err, ErrRejected):
		jsonhttp.Error(w, http.StatusUnauthorized, "invalid_token")
		return
	case err != nil:
		observability.Error(r.Context(), h.Logger, "refresh failed", err)
		jsonhttp.Error(w, http.StatusServiceUnavailable, "unavailable")
		return
	}
	jsonhttp.Write(w, http.StatusOK, tokencheck.NewTokenBody(result.Identity.Body(), result.Token, result.ExpiresAt))
}
