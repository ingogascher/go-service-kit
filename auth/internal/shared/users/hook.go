package users

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/ingogascher/go-service-kit/tokencheck"
)

// DB is the database of the auth service as a hook or a claim source of the project sees it: the transaction of the
// change (hook) or the pool (claims).
type DB interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// The kinds of a change of a user that sends ChangedEvent.
const (
	ChangeCreated     = "created"
	ChangeRole        = "role_changed"
	ChangeDeactivated = "deactivated"
	ChangeReactivated = "reactivated"
)

// Change is a change of a user as the hook of the project sees it.
type Change struct {
	UserID string
	Kind   string
	Role   tokencheck.Role
	Status string // "active" or "deactivated", as in ChangedEvent
}

// Hook is called in the transaction of every change that sends ChangedEvent, before the event is stored; an error
// undoes the change.
type Hook func(ctx context.Context, db DB, c Change) error
