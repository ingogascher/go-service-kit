package messaging

import (
	"context"
	"fmt"
	"time"

	"gorm.io/gorm"

	"github.com/ingogascher/go-service-kit/observability"
)

// outboxBatch is how many stored events one round sends at most.
const outboxBatch = 100

// Outbox publishes the events stored with a change at least once: Add stores the event in the transaction of the
// change, Run sends what is stored and deletes it after the broker's confirmation — again after a failure, a restart
// of the service or of RabbitMQ.
type Outbox struct {
	db     *gorm.DB
	client *Client
	wake   chan struct{}
}

// NewOutbox is the outbox in the database, sent through the client.
func NewOutbox(db *gorm.DB, client *Client) *Outbox {
	return &Outbox{db: db, client: client, wake: make(chan struct{}, 1)}
}

// Add stores the event in the transaction tx of the change; it is sent once the transaction is committed.
func (o *Outbox) Add(ctx context.Context, tx *gorm.DB, e Event) error {
	if err := (outboxRepository{db: tx}).add(ctx, e); err != nil {
		return fmt.Errorf("messaging: storing %s %s: %w", e.Name, e.ID, err)
	}
	return nil
}

// Forget removes a deleted user from the waiting events, in the transaction tx of the deletion: the events isAbout picks
// are not sent any more, the others stay in their place and no longer name the user who caused them. An event that is
// being sent right now is locked by Run, so tx waits until it is out, or fails after the limit of a query:
// an event stored after Forget always follows it.
func (o *Outbox) Forget(ctx context.Context, tx *gorm.DB, userID string, isAbout func(Event) bool) error {
	waiting := outboxRepository{db: tx}
	events, err := waiting.all(ctx)
	if err != nil {
		return fmt.Errorf("messaging: reading the waiting events: %w", err)
	}
	for _, stored := range events {
		switch {
		case isAbout(stored.event):
			err = waiting.remove(ctx, stored.position)
		case stored.event.User.ID == userID:
			err = waiting.removeUser(ctx, stored)
		}
		if err != nil {
			return fmt.Errorf("messaging: forgetting a user in %s %s: %w", stored.event.Name, stored.event.ID, err)
		}
	}
	return nil
}

// Wake asks Run to send at once (after a commit) instead of at its next interval.
func (o *Outbox) Wake() {
	select {
	case o.wake <- struct{}{}:
	default:
	}
}

// Run sends the stored events in the order of their storing until ctx ends; a failed send is logged with name and ID
// of the event and tried again after the retry interval.
func (o *Outbox) Run(ctx context.Context) {
	for {
		if err := o.sendStored(ctx); err != nil && ctx.Err() == nil {
			observability.Error(ctx, o.client.cfg.Logger, "stored events not sent; next attempt after the retry interval", err,
				"event.name", "messaging.outbox_failed")
		}
		select {
		case <-ctx.Done():
			return
		case <-o.wake:
		case <-time.After(o.client.cfg.RetryInterval):
		}
	}
}

// sendStored sends the stored events, oldest first, and deletes each after its confirmation; it stops at the first
// that fails (Publish logs it), so the order holds. The events are locked: a second instance waits, at most until the
// limit of a query, and tries again in its next round.
func (o *Outbox) sendStored(ctx context.Context) error {
	return o.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		waiting := outboxRepository{db: tx}
		events, err := waiting.oldest(ctx, outboxBatch)
		if err != nil {
			return err
		}
		for _, stored := range events {
			if !o.sent(ctx, stored.event) {
				break // this and the rest wait for the next round
			}
			if err := waiting.remove(ctx, stored.position); err != nil {
				return err
			}
		}
		return nil
	})
}

// sent publishes the event and tells whether RabbitMQ confirmed it; Publish logs a failure with name and ID.
func (o *Outbox) sent(ctx context.Context, e Event) bool {
	return o.client.Publish(ctx, e) == nil
}
