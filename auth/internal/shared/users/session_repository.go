package users

import (
	"context"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/ingogascher/go-service-kit/database"
)

// Session is a sign-in of a user; EndedAt is nil while it is open.
type Session struct {
	ID, UserID string
	CreatedAt  time.Time
	EndedAt    *time.Time
}

// sessionRow is the table class of the sessions.
type sessionRow struct {
	ID        string `gorm:"primaryKey"`
	UserID    string
	CreatedAt time.Time
	EndedAt   *time.Time
}

// TableName names the table.
func (sessionRow) TableName() string { return "sessions" }

// SessionRepository reads and writes the sessions, in the transaction it is created on.
type SessionRepository struct {
	database.Repository[Session, sessionRow, string]
	db *gorm.DB
}

// NewSessionRepository is the repository of the sessions on the database or the transaction db.
func NewSessionRepository(db *gorm.DB) SessionRepository {
	return SessionRepository{db: db, Repository: database.NewRepository[Session, sessionRow, string](db,
		func(s Session) sessionRow { return sessionRow(s) }, func(r sessionRow) Session { return Session(r) })}
}

// End ends the session of the user; an ended session keeps its end.
func (r SessionRepository) End(ctx context.Context, id, userID string) error {
	return r.end(r.db.WithContext(ctx).Where(map[string]any{"id": id, "user_id": userID}))
}

// EndAll ends every open session of the user except keep ("" none).
func (r SessionRepository) EndAll(ctx context.Context, userID, keep string) error {
	open := r.db.WithContext(ctx).Where(map[string]any{"user_id": userID})
	if keep != "" {
		open = open.Not(map[string]any{"id": keep})
	}
	return r.end(open)
}

// DeleteAll removes every session of the user.
func (r SessionRepository) DeleteAll(ctx context.Context, userID string) error {
	return r.db.WithContext(ctx).Where(map[string]any{"user_id": userID}).Delete(&sessionRow{}).Error
}

func (r SessionRepository) end(sessions *gorm.DB) error {
	return sessions.Model(&sessionRow{}).Where(clause.Eq{Column: "ended_at", Value: nil}).
		UpdateColumn("ended_at", time.Now().UTC()).Error
}
