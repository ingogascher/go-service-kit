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

// outboxRow is the table class of the waiting events. Trace holds the trace context and, under names of their own, the
// user of the event, as JSON.
type outboxRow struct {
	Position   int64     `gorm:"primaryKey;autoIncrement"`
	ID         string    `gorm:"not null;uniqueIndex:event_outbox_id_unique"`
	Name       string    `gorm:"not null"`
	OccurredAt time.Time `gorm:"not null"`
	Body       string    `gorm:"not null"`
	Trace      string    `gorm:"not null"`
}

// TableName names the table.
func (outboxRow) TableName() string { return OutboxTable }

// CreateOutboxTable creates the table of the waiting events, for a migration of the service.
func CreateOutboxTable(tx *gorm.DB) error {
	return tx.Migrator().CreateTable(&outboxRow{})
}

// storedEvent is a waiting event with its place in the order.
type storedEvent struct {
	position int64
	event    Event
}

// outboxRepository reads and writes the waiting events, in the transaction db.
type outboxRepository struct{ db *gorm.DB }

// add stores the event behind the others.
func (r outboxRepository) add(ctx context.Context, e Event) error {
	carried := propagation.MapCarrier{}
	maps.Copy(carried, e.Trace)
	e.User.writeTo(carried)
	trace, err := json.Marshal(carried)
	if err != nil {
		return err
	}
	return r.db.WithContext(ctx).Create(&outboxRow{
		ID: e.ID, Name: e.Name, OccurredAt: e.OccurredAt, Body: string(e.Body), Trace: string(trace)}).Error
}

// oldest are the first events in their order, at most limit, locked until the transaction ends.
func (r outboxRepository) oldest(ctx context.Context, limit int) ([]storedEvent, error) {
	var rows []outboxRow
	err := r.db.WithContext(ctx).Clauses(clause.Locking{Strength: clause.LockingStrengthUpdate}).
		Order(clause.OrderByColumn{Column: clause.PrimaryColumn}).Limit(limit).Find(&rows).Error
	if err != nil {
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

// remove deletes the event at the position.
func (r outboxRepository) remove(ctx context.Context, position int64) error {
	return r.db.WithContext(ctx).Where(clause.Eq{Column: clause.PrimaryColumn, Value: position}).Delete(&outboxRow{}).Error
}
