// Package web holds what the HTTP handlers of the auth service share: the answer body of a user, the
// security events in the log and the limit of request bodies.
package web

import (
	"context"
	"log/slog"

	"github.com/ingogascher/go-service-kit/tokencheck"

	"github.com/ingogascher/go-service-kit/auth/internal/shared/users"
)

// MaxBodyBytes limits every request body of the auth service.
const MaxBodyBytes = 16 << 10

// User is the answer body of the user management.
type User struct {
	UserID string `json:"user_id"`
	Name   string `json:"name"`
	Role   string `json:"role"`
	Active bool   `json:"active"`
}

// UserOf is the answer body of a stored user.
func UserOf(u users.User) User {
	return User{UserID: u.ID, Name: u.Name, Role: string(u.Role), Active: u.Active}
}

// IdentityOf is the answer body about the signed-in person, from the stored user.
func IdentityOf(u users.User) tokencheck.IdentityBody {
	return tokencheck.IdentityBody{UserID: u.ID, Name: u.Name, Role: u.Role, MustChangePassword: u.MustChangePassword}
}

// Results of a security event.
const (
	ResultSuccess  = "success"
	ResultFailure  = "failure"
	ResultLocked   = "locked"
	ResultRejected = "rejected"
)

// Event logs a security event: who (user ID, never a name), what, with which result. attrs are extra attributes
// such as target_user_id or reason.
func Event(ctx context.Context, logger *slog.Logger, event, userID, result string, attrs ...any) {
	args := []any{slog.String("event.name", event), slog.String("result", result)}
	if userID != "" {
		args = append(args, slog.String("user.id", userID))
	}
	logger.InfoContext(ctx, "security event", append(args, attrs...)...)
}
