package messaging

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.opentelemetry.io/otel/propagation"

	"github.com/ingogascher/go-service-kit/observability"
)

// OutboxTable is the table of events that belong to a change in the service's database and are not yet confirmed by
// RabbitMQ (transactional outbox). Every service that publishes such events has it in its migrations:
//
//	CREATE TABLE IF NOT EXISTS event_outbox (
//	    position    bigserial PRIMARY KEY,
//	    id          uuid NOT NULL UNIQUE,
//	    name        text NOT NULL,
//	    occurred_at timestamptz NOT NULL,
//	    body        jsonb NOT NULL,
//	    trace       jsonb NOT NULL DEFAULT '{}'
//	);
//
// The column trace holds the trace context and, under names of their own, the user of the event.
const OutboxTable = "event_outbox"

// outboxBatch is how many stored events one round sends at most.
const outboxBatch = 100

// Outbox publishes the events stored with a change at least once: Add stores the event in the transaction of the
// change, Run sends what is stored and deletes it after the broker's confirmation — again after a failure, a restart
// of the service or of RabbitMQ.
type Outbox struct {
	pool   *pgxpool.Pool
	client *Client
	wake   chan struct{}
}

// NewOutbox is the outbox in the pool's database, sent through the client.
func NewOutbox(pool *pgxpool.Pool, client *Client) *Outbox {
	return &Outbox{pool: pool, client: client, wake: make(chan struct{}, 1)}
}

// Add stores the event in the transaction of the change; it is sent once the transaction is committed.
func (o *Outbox) Add(ctx context.Context, tx pgx.Tx, e Event) error {
	carried := propagation.MapCarrier{}
	maps.Copy(carried, e.Trace)
	e.User.writeTo(carried)
	trace, err := json.Marshal(carried)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, "INSERT INTO "+OutboxTable+" (id, name, occurred_at, body, trace) VALUES ($1, $2, $3, $4, $5)",
		e.ID, e.Name, e.OccurredAt, e.Body, trace)
	if err != nil {
		return fmt.Errorf("messaging: storing %s %s: %w", e.Name, e.ID, err)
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
// that fails (Publish logs it), so the order holds. Rows are locked: a second instance sends the others.
func (o *Outbox) sendStored(ctx context.Context) error {
	return pgx.BeginFunc(ctx, o.pool, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, "SELECT position, id::text, name, occurred_at, body, trace FROM "+OutboxTable+
			" ORDER BY position LIMIT $1 FOR UPDATE SKIP LOCKED", outboxBatch)
		if err != nil {
			return err
		}
		type stored struct {
			position int64
			event    Event
		}
		var pending []stored
		for rows.Next() {
			var s stored
			var body, trace []byte
			if err := rows.Scan(&s.position, &s.event.ID, &s.event.Name, &s.event.OccurredAt, &body, &trace); err != nil {
				rows.Close()
				return err
			}
			s.event.Body = body
			_ = json.Unmarshal(trace, &s.event.Trace)
			s.event.User = readUser(propagation.MapCarrier(s.event.Trace))
			pending = append(pending, s)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		for _, s := range pending {
			if !o.sent(ctx, s.event) {
				break // this and the rest wait for the next round
			}
			if _, err := tx.Exec(ctx, "DELETE FROM "+OutboxTable+" WHERE position = $1", s.position); err != nil {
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
