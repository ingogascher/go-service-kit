package messaging

import (
	"context"

	"go.opentelemetry.io/otel/propagation"

	"github.com/ingogascher/go-service-kit/tokencheck"
)

// Names of the user among the headers of a message and, in the outbox, beside the trace. A message carries both or
// neither; it never carries the token or the name of the user.
const (
	userIDHeader   = "x-user-id"
	userRoleHeader = "x-user-role"
)

// User is who caused an event: the user ID and the role from the verified token of the request.
type User struct {
	ID   string
	Role tokencheck.Role
}

// eventUserKey is the context key of the user of the event being processed (the zero User if it names none).
type eventUserKey struct{}

// UserFrom is the user behind ctx, false if there is none: in a handler of this package who caused the event, in a
// request behind tokencheck.RequireRoles who sent it. A right that needs a role is missing without a user.
func UserFrom(ctx context.Context) (User, bool) {
	if u, ok := ctx.Value(eventUserKey{}).(User); ok {
		return u, u != User{}
	}
	id, ok := tokencheck.IdentityFrom(ctx)
	if !ok {
		return User{}, false
	}
	return User{ID: id.UserID, Role: id.Role}, true
}

// writeTo puts the user into the carrier; no user leaves it as it is.
func (u User) writeTo(carrier propagation.TextMapCarrier) {
	if u == (User{}) {
		return
	}
	carrier.Set(userIDHeader, u.ID)
	carrier.Set(userRoleHeader, string(u.Role))
}

// readUser is the user in the carrier; the zero User if the ID or the role is missing.
func readUser(carrier propagation.TextMapCarrier) User {
	u := User{ID: carrier.Get(userIDHeader), Role: tokencheck.Role(carrier.Get(userRoleHeader))}
	if u.ID == "" || u.Role == "" {
		return User{}
	}
	return u
}
