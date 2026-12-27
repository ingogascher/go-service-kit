package refresh

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ingogascher/go-service-kit/tokencheck"
)

// PostgresStore reads sessions from the database of the auth service.
type PostgresStore struct{ Pool *pgxpool.Pool }

var uuidPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// Session returns the session with its user.
func (s PostgresStore) Session(ctx context.Context, sessionID string) (Session, error) {
	if !uuidPattern.MatchString(sessionID) {
		return Session{}, ErrNotFound
	}
	var out Session
	var ended *time.Time
	var role string
	err := s.Pool.QueryRow(ctx, `SELECT s.user_id::text, s.created_at, s.ended_at, u.name, u.role, u.active, u.must_change_password
		FROM sessions s JOIN users u ON u.id = s.user_id WHERE s.id = $1`, sessionID).
		Scan(&out.UserID, &out.CreatedAt, &ended, &out.UserName, &role, &out.UserActive, &out.MustChangePassword)
	if errors.Is(err, pgx.ErrNoRows) {
		return Session{}, ErrNotFound
	}
	if err != nil {
		return Session{}, fmt.Errorf("session: %w", err)
	}
	out.Ended = ended != nil
	out.UserRole = tokencheck.Role(role)
	return out, nil
}
