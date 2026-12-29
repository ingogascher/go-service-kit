package messaging

import (
	"time"

	"gorm.io/gorm"
)

// outbox0001 is the table of the waiting events as CreateOutboxTable creates it. Applied migrations use it, so it never
// changes: a change of the table is a new migration. Trace holds the trace context and, under names of their own, the
// user of the event, as JSON.
type outbox0001 struct {
	Position   int64     `gorm:"primaryKey;autoIncrement"`
	ID         string    `gorm:"not null;uniqueIndex:event_outbox_id_unique"`
	Name       string    `gorm:"not null"`
	OccurredAt time.Time `gorm:"not null"`
	Body       string    `gorm:"not null"`
	Trace      string    `gorm:"not null"`
}

// TableName names the table.
func (outbox0001) TableName() string { return OutboxTable }

// CreateOutboxTable creates the table of the waiting events, for a migration of the service.
func CreateOutboxTable(tx *gorm.DB) error {
	return tx.Migrator().CreateTable(&outbox0001{})
}
