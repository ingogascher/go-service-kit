package messaging

import (
	"context"
	"encoding/json"
	"maps"
	"time"

	"go.opentelemetry.io/otel/propagation"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// OutboxTable is the table of events that belong to a change in the service's database and are not yet confirmed by
// RabbitMQ (transactional outbox). Every service that publishes such events has CreateOutboxTable in its migrations.
const OutboxTable = "event_outbox"

// outboxRow is the table class of the waiting events; Trace also carries the user of the event.
type outboxRow struct {
	Position   int64 `gorm:"primaryKey;autoIncrement"`
	ID         string
	Name       string
	OccurredAt time.Time
	Body       string
	Trace      string
}

// TableName names the table.
func (outboxRow) TableName() string { return OutboxTable }

// storedEvent is a waiting event with its place in the order.
type storedEvent struct {
	position int64
	event    Event
}

// outboxRepository reads and writes the waiting events, in the transaction db.
type outboxRepository struct{ db *gorm.DB }

// add stores the event behind the others.
func (r outboxRepository) add(ctx context.Context, e Event) error {
	trace, err := traceColumn(e)
	if err != nil {
		return err
	}
	return r.db.WithContext(ctx).Create(&outboxRow{
		ID: e.ID, Name: e.Name, OccurredAt: e.OccurredAt, Body: string(e.Body), Trace: trace}).Error
}

// traceColumn is the trace of the event with its user, as JSON.
func traceColumn(e Event) (string, error) {
	carried := propagation.MapCarrier{}
	maps.Copy(carried, e.Trace)
	e.User.writeTo(carried)
	trace, err := json.Marshal(carried)
	return string(trace), err
}

// oldest are the first events in their order, at most limit, locked until the transaction ends.
func (r outboxRepository) oldest(ctx context.Context, limit int) ([]storedEvent, error) {
	return r.list(r.db.WithContext(ctx).Clauses(clause.Locking{Strength: clause.LockingStrengthUpdate}).Limit(limit))
}

// all are all events in their order, not locked.
func (r outboxRepository) all(ctx context.Context) ([]storedEvent, error) {
	return r.list(r.db.WithContext(ctx))
}

// list are the events the query finds, in their order.
func (r outboxRepository) list(query *gorm.DB) ([]storedEvent, error) {
	var rows []outboxRow
	if err := query.Order(clause.OrderByColumn{Column: clause.PrimaryColumn}).Find(&rows).Error; err != nil {
		return nil, err
	}
	events := make([]storedEvent, len(rows))
	for i, row := range rows {
		e := Event{ID: row.ID, Name: row.Name, OccurredAt: row.OccurredAt, Body: []byte(row.Body)}
		_ = json.Unmarshal([]byte(row.Trace), &e.Trace)
		e.User = readUser(propagation.MapCarrier(e.Trace))
		events[i] = storedEvent{position: row.Position, event: e}
	}
	return events, nil
}

// removeUser stores the event without the user who caused it.
func (r outboxRepository) removeUser(ctx context.Context, stored storedEvent) error {
	e := stored.event
	delete(e.Trace, userIDHeader)
	delete(e.Trace, userRoleHeader)
	e.User = User{}
	trace, err := traceColumn(e)
	if err != nil {
		return err
	}
	return r.db.WithContext(ctx).Model(&outboxRow{}).Where(clause.Eq{Column: clause.PrimaryColumn, Value: stored.position}).
		UpdateColumn("trace", trace).Error
}

// remove deletes the event at the position.
func (r outboxRepository) remove(ctx context.Context, position int64) error {
	return r.db.WithContext(ctx).Where(clause.Eq{Column: clause.PrimaryColumn, Value: position}).Delete(&outboxRow{}).Error
}
