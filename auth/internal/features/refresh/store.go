package refresh

import (
	"context"
	"fmt"

	"gorm.io/gorm"

	"github.com/ingogascher/go-service-kit/auth/internal/shared/users"
)

// DatabaseStore reads sessions from the database of the auth service.
type DatabaseStore struct {
	sessions users.SessionRepository
	users    users.UserRepository
}

// NewDatabaseStore is the store on the database.
func NewDatabaseStore(db *gorm.DB) DatabaseStore {
	return DatabaseStore{sessions: users.NewSessionRepository(db), users: users.NewUserRepository(db)}
}

// Session returns the session with its user.
func (s DatabaseStore) Session(ctx context.Context, sessionID string) (Session, error) {
	id, ok := users.CanonicalID(sessionID)
	if !ok {
		return Session{}, ErrNotFound
	}
	session, ok, err := s.sessions.ByKey(ctx, id)
	if err != nil {
		return Session{}, fmt.Errorf("session: %w", err)
	}
	if !ok {
		return Session{}, ErrNotFound
	}
	user, ok, err := s.users.ByKey(ctx, session.UserID)
	if err != nil {
		return Session{}, fmt.Errorf("session: %w", err)
	}
	if !ok {
		return Session{}, ErrNotFound
	}
	return Session{UserID: user.ID, CreatedAt: session.CreatedAt, Ended: session.EndedAt != nil, UserName: user.Name, UserRole: user.Role,
		UserActive: user.Active, MustChangePassword: user.MustChangePassword}, nil
}
