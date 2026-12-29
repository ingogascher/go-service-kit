// Package users stores the users and their sessions in the database of the auth service. Names are unique regardless
// of case; the last active admin can neither be deactivated or deleted nor lose the admin role.
package users

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/ingogascher/go-service-kit/tokencheck"
)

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

// Store changes users and sessions, each change in one transaction. Every change of a user (create, role, deactivate,
// reactivate) stores ChangedEvent in its transaction, a deletion DeletedEvent.
type Store struct {
	db     *gorm.DB
	outbox Outbox
	hook   Hook
}

// NewStore returns the store on the database; every change of a user stores its event in the outbox (S-024) after the
// hook of the project (nil: none).
func NewStore(db *gorm.DB, outbox Outbox, hook Hook) *Store {
	return &Store{db: db, outbox: outbox, hook: hook}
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

// CanonicalID is the ID as it is stored; false if id is no UUID, which is never found.
func CanonicalID(id string) (string, bool) { return strings.ToLower(id), uuidPattern.MatchString(id) }

// found turns the answer of a repository into the one of the store: ErrNotFound for nothing.
func found(u User, ok bool, err error) (User, error) {
	if err == nil && !ok {
		return User{}, ErrNotFound
	}
	return u, err
}

// Count is the number of users.
func (s *Store) Count(ctx context.Context) (int, error) { return NewUserRepository(s.db).Count(ctx) }

// RolesOutside are the roles of users that are not in the set, in alphabetical order.
func (s *Store) RolesOutside(ctx context.Context, set []tokencheck.Role) ([]string, error) {
	return NewUserRepository(s.db).RolesOutside(ctx, set)
}

// ByName finds a user by name regardless of case.
func (s *Store) ByName(ctx context.Context, name string) (User, error) {
	return found(NewUserRepository(s.db).ByName(ctx, name))
}

// ByID finds a user by ID.
func (s *Store) ByID(ctx context.Context, id string) (User, error) {
	id, ok := CanonicalID(id)
	if !ok {
		return User{}, ErrNotFound
	}
	return found(NewUserRepository(s.db).ByKey(ctx, id))
}

// SignedIn finds the active user with this open session; ErrNotFound when the session has ended or belongs to someone
// else, or the user is deactivated.
func (s *Store) SignedIn(ctx context.Context, id, sessionID string) (User, error) {
	sessionID, ok := CanonicalID(sessionID)
	if !ok {
		return User{}, ErrNotFound
	}
	u, err := s.ByID(ctx, id)
	if err != nil {
		return User{}, err
	}
	session, ok, err := NewSessionRepository(s.db).ByKey(ctx, sessionID)
	if err != nil {
		return User{}, err
	}
	if !ok || session.UserID != u.ID || session.EndedAt != nil || !u.Active {
		return User{}, ErrNotFound
	}
	return u, nil
}

// List returns all users by name, without their password hashes.
func (s *Store) List(ctx context.Context) ([]User, error) {
	return NewUserRepository(s.db).AllByName(ctx)
}

// Create stores a new active user; the password is a start password.
func (s *Store) Create(ctx context.Context, name string, role tokencheck.Role, hash string) (User, error) {
	now := time.Now().UTC()
	u := User{ID: uuid.NewString(), Name: name, Role: role, Active: true, PasswordHash: hash, MustChangePassword: true, CreatedAt: now, UpdatedAt: now}
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		err := NewUserRepository(tx).Save(ctx, u)
		if errors.Is(err, gorm.ErrDuplicatedKey) {
			return ErrNameTaken // the ID is new, only the name can be taken
		}
		if err != nil {
			return err
		}
		return s.RecordChange(ctx, tx, u, ChangeCreated)
	})
	if err != nil {
		return User{}, err
	}
	s.sent()
	return u, nil
}

// errUnchanged: the user already is as the change wants (a call without change); nothing is written.
var errUnchanged = errors.New("users: unchanged")

// changeRecorded is change that also records the change in the same transaction (RecordChange); a call without change
// records nothing.
func (s *Store) changeRecorded(ctx context.Context, id, kind string, edit func(tx *gorm.DB, u *User, otherAdmins int) error) (User, bool, error) {
	u, changed, err := s.change(ctx, id, edit, func(tx *gorm.DB, u User) error { return s.RecordChange(ctx, tx, u, kind) })
	if err == nil && changed {
		s.sent()
	}
	return u, changed, err
}

// change edits the user in one transaction: edit gets the locked user and the number of other active admins, what it
// changes is saved, then after runs (nil: nothing more to do). When edit returns errUnchanged nothing is saved, after
// does not run and changed is false. A second change of the same user waits for the lock and then sees the first one.
func (s *Store) change(ctx context.Context, id string, edit func(tx *gorm.DB, u *User, otherAdmins int) error,
	after func(tx *gorm.DB, u User) error) (u User, changed bool, err error) {
	id, ok := CanonicalID(id)
	if !ok {
		return User{}, false, ErrNotFound
	}
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		repository := NewUserRepository(tx)
		var others int
		var err error
		if u, others, err = lock(ctx, repository, id); err != nil {
			return err
		}
		if err := edit(tx, &u, others); err != nil {
			return err
		}
		u.UpdatedAt = time.Now().UTC()
		if err := repository.Save(ctx, u); err != nil || after == nil {
			return err
		}
		return after(tx, u)
	})
	if errors.Is(err, errUnchanged) {
		return u, false, nil
	}
	if err != nil {
		return User{}, false, err
	}
	return u, true, nil
}

// lock is the user, locked until the transaction ends, and the number of other active admins.
func lock(ctx context.Context, repository UserRepository, id string) (User, int, error) {
	// Lock the admins first, so two changes cannot each leave the other as last admin.
	if _, err := repository.LockActiveAdmins(ctx); err != nil {
		return User{}, 0, err
	}
	u, err := found(repository.LockByID(ctx, id))
	if err != nil {
		return User{}, 0, err
	}
	// Count only now: a query that waited for a lock does not see an admin who came up meanwhile.
	others, err := repository.OtherActiveAdmins(ctx, id)
	return u, others, err
}

// lastAdmin tells whether u is an active admin and no other active admin exists.
func lastAdmin(u *User, others int) bool {
	return u.Role == tokencheck.RoleAdmin && u.Active && others == 0
}

// SetRole changes the role; the sessions stay open (the next renewal carries the new role). changed is false when the
// user already has the role: nothing is written, no hook, no event.
func (s *Store) SetRole(ctx context.Context, id string, role tokencheck.Role) (User, bool, error) {
	return s.changeRecorded(ctx, id, ChangeRole, func(_ *gorm.DB, u *User, others int) error {
		if u.Role == role {
			return errUnchanged
		}
		if role != tokencheck.RoleAdmin && lastAdmin(u, others) {
			return ErrLastAdmin
		}
		u.Role = role
		return nil
	})
}

// SetActive activates or deactivates; deactivating ends every session of the user. changed is false when the user
// already is in that state: nothing is written, no hook, no event.
func (s *Store) SetActive(ctx context.Context, id string, active bool) (User, bool, error) {
	kind := ChangeDeactivated
	if active {
		kind = ChangeReactivated
	}
	return s.changeRecorded(ctx, id, kind, func(tx *gorm.DB, u *User, others int) error {
		if u.Active == active {
			return errUnchanged
		}
		if !active && lastAdmin(u, others) {
			return ErrLastAdmin
		}
		u.Active = active
		if active {
			return nil
		}
		return NewSessionRepository(tx).EndAll(ctx, u.ID, "")
	})
}

// Delete removes the user with his sessions for good and stores DeletedEvent; the last active admin stays
// (ErrLastAdmin).
func (s *Store) Delete(ctx context.Context, id string) error {
	id, ok := CanonicalID(id)
	if !ok {
		return ErrNotFound
	}
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		repository := NewUserRepository(tx)
		u, others, err := lock(ctx, repository, id)
		if err != nil {
			return err
		}
		if lastAdmin(&u, others) {
			return ErrLastAdmin
		}
		if err := NewSessionRepository(tx).DeleteAll(ctx, id); err != nil {
			return err
		}
		if _, err := repository.Delete(ctx, id); err != nil {
			return err
		}
		return s.recordDeletion(ctx, tx, id)
	})
	if err != nil {
		return err
	}
	s.sent()
	return nil
}

// ChangePassword stores the hash of the password the user chose and ends every session of the user except keep.
// ErrPasswordChanged if the stored hash is no longer verified, the one the current password was checked against:
// a reset by an admin meanwhile wins.
func (s *Store) ChangePassword(ctx context.Context, id, verified, hash, keep string) (User, error) {
	u, _, err := s.change(ctx, id, func(tx *gorm.DB, u *User, _ int) error {
		if u.PasswordHash != verified {
			return ErrPasswordChanged
		}
		return storePassword(ctx, tx, u, hash, false, keep)
	}, nil)
	return u, err
}

// SetStartPassword stores the hash of a password the user has to change and ends every session of the user.
func (s *Store) SetStartPassword(ctx context.Context, id, hash string) (User, error) {
	u, _, err := s.change(ctx, id, func(tx *gorm.DB, u *User, _ int) error {
		return storePassword(ctx, tx, u, hash, true, "")
	}, nil)
	return u, err
}

func storePassword(ctx context.Context, tx *gorm.DB, u *User, hash string, mustChange bool, keep string) error {
	u.PasswordHash, u.MustChangePassword = hash, mustChange
	keep, ok := CanonicalID(keep)
	if !ok {
		keep = ""
	}
	return NewSessionRepository(tx).EndAll(ctx, u.ID, keep)
}

// OpenSession starts a session of the user and returns its ID. ErrPasswordChanged if the user is deactivated or the
// stored hash is no longer verified, the one the password was checked against: an admin meanwhile wins. The row lock
// lets a change of the user wait, which then ends this session too.
func (s *Store) OpenSession(ctx context.Context, userID, verified string) (string, error) {
	id := uuid.NewString()
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		u, ok, err := NewUserRepository(tx).LockByID(ctx, userID)
		if err != nil {
			return err
		}
		if !ok || !u.Active || u.PasswordHash != verified {
			return ErrPasswordChanged
		}
		return NewSessionRepository(tx).Save(ctx, Session{ID: id, UserID: u.ID, CreatedAt: time.Now().UTC()})
	})
	if err != nil {
		return "", err
	}
	return id, nil
}

// EndSession ends the session if it belongs to the user; an ended or unknown session is no error.
func (s *Store) EndSession(ctx context.Context, sessionID, userID string) error {
	sessionID, isSession := CanonicalID(sessionID)
	userID, isUser := CanonicalID(userID)
	if !isSession || !isUser {
		return nil
	}
	return NewSessionRepository(s.db).End(ctx, sessionID, userID)
}

// DB is the database of the store (for the transaction a feature owns).
func (s *Store) DB() *gorm.DB { return s.db }
