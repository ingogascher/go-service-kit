// Package signedin checks on the routes of the auth service that the person of a verified token may still act: the
// session is open, the account active and the role still allowed. A token alone tells it only as of its issue.
package signedin

import (
	"errors"
	"log/slog"
	"net/http"
	"slices"

	"github.com/ingogascher/go-service-kit/jsonhttp"
	"github.com/ingogascher/go-service-kit/observability"
	"github.com/ingogascher/go-service-kit/tokencheck"

	"github.com/ingogascher/go-service-kit/auth/internal/shared/users"
)

// Check looks the person up in the database.
type Check struct {
	Users  *users.Store
	Logger *slog.Logger
}

// Routes are the routes with the check in front of every handler that is neither public nor on the pattern tokenOnly,
// which answers from the token alone.
func (c Check) Routes(table []tokencheck.Route, tokenOnly string) []tokencheck.Route {
	checked := slices.Clone(table)
	for i, route := range checked {
		if !route.Public && route.Pattern != tokenOnly {
			checked[i].Handler = c.before(route.Handler, route.Roles)
		}
	}
	return checked
}

// before answers 401 without an open session of an active account and 403 without one of the roles; behind
// tokencheck.RequireRoles.
func (c Check) before(next http.Handler, roles []tokencheck.Role) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id, _ := tokencheck.IdentityFrom(r.Context())
		user, err := c.Users.SignedIn(r.Context(), id.UserID, id.SessionID)
		switch {
		case errors.Is(err, users.ErrNotFound):
			jsonhttp.Error(w, http.StatusUnauthorized, "unauthorized")
		case err != nil:
			observability.Error(r.Context(), c.Logger, "session check failed", err)
			jsonhttp.Error(w, http.StatusServiceUnavailable, "unavailable")
		case !slices.Contains(roles, user.Role):
			jsonhttp.Error(w, http.StatusForbidden, "forbidden")
		default:
			next.ServeHTTP(w, r)
		}
	})
}
