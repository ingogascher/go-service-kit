// Package users stores the users and their sessions in the database of the auth service. Names are unique regardless
// of case; the last active admin can neither be deactivated nor lose the admin role.
package users

import (
	"context"
	"errors"
	"regexp"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ingogascher/go-service-kit/tokencheck"
)

// User is a stored user.
type User struct {
	ID           string
	Name         string
	Role         tokencheck.Role
	Active       bool
	PasswordHash string
	// MustChangePassword: the password is a start password, one the person did not choose.
	MustChangePassword bool
}

// Errors of the store.
var (
	ErrNotFound  = errors.New("users: not found")
	ErrNameTaken = errors.New("users: name taken")
	ErrLastAdmin = errors.New("users: last active admin")
	// ErrPasswordChanged: the password is no longer the one that was verified, or at a login the user is deactivated.
	ErrPasswordChanged = errors.New("users: password changed meanwhile")
	// ErrHook wraps the error of the project's hook on a user change; the change did not happen.
	ErrHook        = errors.New("users: hook on user change failed")
	ErrInvalidName = errors.New("invalid_name: a user name has 1 to 64 characters from a-z, A-Z, 0-9 and . _ - @ +")
)

// nameIndex is the unique index on lower(name) (migration 0001).
const nameIndex = "users_name_key"

// Store is the database of users and sessions. Every change of a user (create, role, deactivate, reactivate) stores
// ChangedEvent in its transaction.
type Store struct {
	pool   *pgxpool.Pool
	outbox Outbox
	hook   Hook
}

// NewStore returns the store on the pool; every change of a user stores its event in the outbox (S-024) after the hook
// of the project (nil: none).
func NewStore(pool *pgxpool.Pool, outbox Outbox, hook Hook) *Store {
	return &Store{pool: pool, outbox: outbox, hook: hook}
}

// CheckName checks the rule for user names (1 to 64 characters from a-z, A-Z, 0-9 and . _ - @ +); a violation is
// ErrInvalidName.
func CheckName(name string) error {
	if !namePattern.MatchString(name) {
		return ErrInvalidName
	}
	return nil
}

// namePattern is the rule for user names: ASCII only (no spaces, control or format characters, no look-alikes), so
// characters and bytes count the same.
var namePattern = regexp.MustCompile(`^[A-Za-z0-9._@+-]{1,64}$`)

var uuidPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// validID tells whether id can be a key; anything else is never found.
func validID(id string) bool { return uuidPattern.MatchString(id) }

const userColumns = "id::text, name, role, active, password_hash, must_change_password"

// ActiveAdminsQuery locks the active admins (in the order of their ID, so concurrent changes wait for each other).
const ActiveAdminsQuery = "SELECT id FROM users WHERE role = 'admin' AND active ORDER BY id FOR UPDATE"

func scanUser(row pgx.Row) (User, error) {
	var u User
	var role string
	err := row.Scan(&u.ID, &u.Name, &role, &u.Active, &u.PasswordHash, &u.MustChangePassword)
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, ErrNotFound
	}
	u.Role = tokencheck.Role(role)
	return u, err
}

// Count is the number of users.
func (s *Store) Count(ctx context.Context) (int, error) {
	var n int
	err := s.pool.QueryRow(ctx, "SELECT count(*) FROM users").Scan(&n)
	return n, err
}

// ByName finds a user by name regardless of case.
func (s *Store) ByName(ctx context.Context, name string) (User, error) {
	return scanUser(s.pool.QueryRow(ctx, "SELECT "+userColumns+" FROM users WHERE lower(name) = lower($1)", name))
}

// ByID finds a user by ID.
func (s *Store) ByID(ctx context.Context, id string) (User, error) {
	if !validID(id) {
		return User{}, ErrNotFound
	}
	return scanUser(s.pool.QueryRow(ctx, "SELECT "+userColumns+" FROM users WHERE id = $1", id))
}

// SignedIn finds the active user with this open session; ErrNotFound when the session has ended or belongs to someone
// else, or the user is deactivated.
func (s *Store) SignedIn(ctx context.Context, id, sessionID string) (User, error) {
	if !validID(id) || !validID(sessionID) {
		return User{}, ErrNotFound
	}
	return scanUser(s.pool.QueryRow(ctx, "SELECT "+userColumns+` FROM users WHERE id = $1 AND active
		AND EXISTS (SELECT 1 FROM sessions WHERE id = $2 AND user_id = $1 AND ended_at IS NULL)`, id, sessionID))
}

// List returns all users by name, without their password hashes.
func (s *Store) List(ctx context.Context) ([]User, error) {
	rows, err := s.pool.Query(ctx, "SELECT id::text, name, role, active FROM users ORDER BY lower(name)")
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (User, error) {
		var u User
		var role string
		err := row.Scan(&u.ID, &u.Name, &role, &u.Active)
		u.Role = tokencheck.Role(role)
		return u, err
	})
}

// Matching are the users with one of the IDs or, regardless of case, one of the names (given in lower case).
func Matching(ctx context.Context, db DB, ids, names []string) ([]User, error) {
	rows, err := db.Query(ctx, "SELECT "+userColumns+" FROM users WHERE id = ANY($1::uuid[]) OR lower(name) = ANY($2)", ids, names)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (User, error) { return scanUser(row) })
}

// Create stores a new active user; the password is a start password.
func (s *Store) Create(ctx context.Context, name string, role tokencheck.Role, hash string) (User, error) {
	var u User
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var err error
		u, err = scanUser(tx.QueryRow(ctx,
			"INSERT INTO users (name, role, password_hash, must_change_password) VALUES ($1, $2, $3, true) RETURNING "+userColumns, name, string(role), hash))
		if err != nil {
			return err
		}
		return s.RecordChange(ctx, tx, u, ChangeCreated)
	})
	if nameTaken(err) {
		return User{}, ErrNameTaken
	}
	if err != nil {
		return User{}, err
	}
	s.sent()
	return u, nil
}

// nameTaken reports whether err is the unique violation of the user name; an error of the project's hook never is.
func nameTaken(err error) bool {
	if errors.Is(err, ErrHook) {
		return false
	}
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == nameIndex
}

// errUnchanged: the user already is as the change wants (a call without change); nothing is written.
var errUnchanged = errors.New("users: unchanged")

// change runs f on the locked target user within a transaction; f gets the number of other active admins.
func (s *Store) change(ctx context.Context, id string, f func(tx pgx.Tx, u User, otherAdmins int) error) (User, error) {
	u, _, err := s.lockedChange(ctx, id, f, func(context.Context, pgx.Tx, User) error { return nil })
	return u, err
}

// changeRecorded is change that also stores the changed user as ChangedEvent in the same transaction; a call without
// change (f returns errUnchanged) stores nothing, calls no hook and tells changed false.
func (s *Store) changeRecorded(ctx context.Context, id, kind string, f func(tx pgx.Tx, u User, otherAdmins int) error) (User, bool, error) {
	u, changed, err := s.lockedChange(ctx, id, f, func(ctx context.Context, tx pgx.Tx, u User) error { return s.RecordChange(ctx, tx, u, kind) })
	if err == nil && changed {
		s.sent()
	}
	return u, changed, err
}

// lockedChange runs f on the locked target user and then after on the changed user, both in one transaction, and
// tells whether f changed the user. When f returns errUnchanged, after does not run and the user is returned as it is.
// A second change of the same user waits for the lock and then sees the first one.
func (s *Store) lockedChange(ctx context.Context, id string, f func(tx pgx.Tx, u User, otherAdmins int) error,
	after func(ctx context.Context, tx pgx.Tx, u User) error) (User, bool, error) {
	if !validID(id) {
		return User{}, false, ErrNotFound
	}
	var result User
	changed := true
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		// Lock the admins first, so two changes cannot each leave the other as last admin.
		if _, err := tx.Exec(ctx, ActiveAdminsQuery); err != nil {
			return err
		}
		u, err := scanUser(tx.QueryRow(ctx, "SELECT "+userColumns+" FROM users WHERE id = $1 FOR UPDATE", id))
		if err != nil {
			return err
		}
		var others int
		if err := tx.QueryRow(ctx, "SELECT count(*) FROM users WHERE role = 'admin' AND active AND id <> $1", id).Scan(&others); err != nil {
			return err
		}
		if err := f(tx, u, others); errors.Is(err, errUnchanged) {
			result, changed = u, false
			return nil
		} else if err != nil {
			return err
		}
		result, err = scanUser(tx.QueryRow(ctx, "SELECT "+userColumns+" FROM users WHERE id = $1", id))
		if err != nil {
			return err
		}
		return after(ctx, tx, result)
	})
	return result, changed, err
}

// lastAdmin tells whether u is an active admin and no other active admin exists.
func lastAdmin(u User, others int) bool {
	return u.Role == tokencheck.RoleAdmin && u.Active && others == 0
}

// SetRole changes the role; the sessions stay open (the next renewal carries the new role). changed is false when the
// user already has the role: nothing is written, no hook, no event.
func (s *Store) SetRole(ctx context.Context, id string, role tokencheck.Role) (User, bool, error) {
	return s.changeRecorded(ctx, id, ChangeRole, func(tx pgx.Tx, u User, others int) error {
		if u.Role == role {
			return errUnchanged
		}
		if role != tokencheck.RoleAdmin && lastAdmin(u, others) {
			return ErrLastAdmin
		}
		_, err := tx.Exec(ctx, "UPDATE users SET role = $2, updated_at = now() WHERE id = $1", id, string(role))
		return err
	})
}

// SetActive activates or deactivates; deactivating ends every session of the user. changed is false when the user
// already is in that state: nothing is written, no hook, no event.
func (s *Store) SetActive(ctx context.Context, id string, active bool) (User, bool, error) {
	kind := ChangeDeactivated
	if active {
		kind = ChangeReactivated
	}
	return s.changeRecorded(ctx, id, kind, func(tx pgx.Tx, u User, others int) error {
		if u.Active == active {
			return errUnchanged
		}
		if !active && lastAdmin(u, others) {
			return ErrLastAdmin
		}
		if _, err := tx.Exec(ctx, "UPDATE users SET active = $2, updated_at = now() WHERE id = $1", id, active); err != nil {
			return err
		}
		if active {
			return nil
		}
		return EndSessions(ctx, tx, id, "")
	})
}

// HasActiveAdmin tells whether an active admin exists.
func HasActiveAdmin(ctx context.Context, tx pgx.Tx) (bool, error) {
	var has bool
	err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM users WHERE role = $1 AND active)", string(tokencheck.RoleAdmin)).Scan(&has)
	return has, err
}

// ChangePassword stores the hash of the password the user chose and ends every session of the user except keep.
// ErrPasswordChanged if the stored hash is no longer verified, the one the current password was checked against:
// a reset by an admin meanwhile wins.
func (s *Store) ChangePassword(ctx context.Context, id, verified, hash, keep string) (User, error) {
	return s.change(ctx, id, func(tx pgx.Tx, u User, _ int) error {
		if u.PasswordHash != verified {
			return ErrPasswordChanged
		}
		return storePassword(ctx, tx, id, hash, false, keep)
	})
}

// SetStartPassword stores the hash of a password the user has to change and ends every session of the user.
func (s *Store) SetStartPassword(ctx context.Context, id, hash string) (User, error) {
	return s.change(ctx, id, func(tx pgx.Tx, _ User, _ int) error {
		return storePassword(ctx, tx, id, hash, true, "")
	})
}

func storePassword(ctx context.Context, tx pgx.Tx, id, hash string, mustChange bool, keep string) error {
	if _, err := tx.Exec(ctx, "UPDATE users SET password_hash = $2, must_change_password = $3, updated_at = now() WHERE id = $1",
		id, hash, mustChange); err != nil {
		return err
	}
	return EndSessions(ctx, tx, id, keep)
}

// EndSessions ends every session of the user except keep ("" none).
func EndSessions(ctx context.Context, tx pgx.Tx, userID, keep string) error {
	if keep != "" && validID(keep) {
		_, err := tx.Exec(ctx, "UPDATE sessions SET ended_at = now() WHERE user_id = $1 AND ended_at IS NULL AND id <> $2", userID, keep)
		return err
	}
	_, err := tx.Exec(ctx, "UPDATE sessions SET ended_at = now() WHERE user_id = $1 AND ended_at IS NULL", userID)
	return err
}

// OpenSession starts a session of the user and returns its ID. ErrPasswordChanged if the user is deactivated or the
// stored hash is no longer verified, the one the password was checked against: an admin meanwhile wins. The row lock
// lets a change of the user wait, which then ends this session too.
func (s *Store) OpenSession(ctx context.Context, userID, verified string) (string, error) {
	var id string
	err := s.pool.QueryRow(ctx, `INSERT INTO sessions (user_id)
		SELECT id FROM users WHERE id = $1 AND active AND password_hash = $2 FOR SHARE RETURNING id::text`, userID, verified).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrPasswordChanged
	}
	return id, err
}

// EndSession ends the session if it belongs to the user; an ended or unknown session is no error.
func (s *Store) EndSession(ctx context.Context, sessionID, userID string) error {
	if !validID(sessionID) || !validID(userID) {
		return nil
	}
	_, err := s.pool.Exec(ctx, "UPDATE sessions SET ended_at = now() WHERE id = $1 AND user_id = $2 AND ended_at IS NULL", sessionID, userID)
	return err
}

// Pool is the database pool of the store (for the queries a feature owns).
func (s *Store) Pool() *pgxpool.Pool { return s.pool }
