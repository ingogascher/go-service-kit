package users

import (
	"context"
	"fmt"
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
	// OccurredAt is the same moment under the name every event uses.
	OccurredAt time.Time `json:"occurred_at"`
}

// Outbox stores an event in the transaction of a change and sends it after the commit (messaging.Outbox).
type Outbox interface {
	Add(ctx context.Context, tx pgx.Tx, e messaging.Event) error
	Wake()
}

// RecordChange calls the hook of the project, once per kind, and stores one event about the user, both in the transaction
// of the change: an error of the hook rolls the change back.
func (s *Store) RecordChange(ctx context.Context, tx pgx.Tx, u User, kinds ...string) error {
	status := "active"
	if !u.Active {
		status = "deactivated"
	}
	if s.hook != nil {
		for _, kind := range kinds {
			if err := s.hook(ctx, tx, Change{UserID: u.ID, Kind: kind, Role: u.Role, Status: status}); err != nil {
				return fmt.Errorf("%w: %w", ErrHook, err)
			}
		}
	}
	now := time.Now().UTC()
	e, err := messaging.NewEvent(ctx, ChangedEvent, changed{UserID: u.ID, Role: u.Role, Status: status, ChangedAt: now, OccurredAt: now})
	if err != nil {
		return err
	}
	return s.outbox.Add(ctx, tx, e)
}

// sent wakes the outbox after a committed change.
func (s *Store) sent() {
	s.outbox.Wake()
}
