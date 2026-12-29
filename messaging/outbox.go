package messaging

import (
	"context"
	"errors"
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

// Forget removes what the waiting events hold about the user.
func (o *Outbox) Forget(context.Context, *gorm.DB, string, func(Event) bool) error {
	return errors.New("not implemented")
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
// that fails (Publish logs it), so the order holds. The events are locked: a second instance waits.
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
