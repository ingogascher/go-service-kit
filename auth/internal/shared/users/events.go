package users

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ingogascher/go-service-kit/messaging"
	"github.com/ingogascher/go-service-kit/tokencheck"
)

// ChangedEvent is the event about a created, changed, deactivated or reactivated user (contract repository,
// schemas/events/auth.user_changed.v1.schema.json). It carries no name and no password.
const ChangedEvent = "auth.user_changed.v1"

// changed is the payload of ChangedEvent.
type changed struct {
	UserID    string          `json:"user_id"`
	Role      tokencheck.Role `json:"role"`
	Status    string          `json:"status"`
	ChangedAt time.Time       `json:"changed_at"`
}

// Outbox stores an event in the transaction of a change and sends it after the commit (messaging.Outbox).
type Outbox interface {
	Add(ctx context.Context, tx pgx.Tx, e messaging.Event) error
	Wake()
}

// recordChange stores the event about the user in the transaction of the change.
func (s *Store) recordChange(ctx context.Context, tx pgx.Tx, u User) error {
	status := "active"
	if !u.Active {
		status = "deactivated"
	}
	e, err := messaging.NewEvent(ctx, ChangedEvent, changed{UserID: u.ID, Role: u.Role, Status: status, ChangedAt: time.Now().UTC()})
	if err != nil {
		return err
	}
	return s.outbox.Add(ctx, tx, e)
}

// sent wakes the outbox after a committed change.
func (s *Store) sent() {
	s.outbox.Wake()
}
