// Package testusers restores the test users of a project in the database of the auth service: missing ones are created,
// changed ones get back name, role, status and password, every other account stays as it is. Whatever changes, changes in
// one transaction; a created user and a changed role or status is reported like a change by an admin. Where this may run
// is decided by the caller (auth.SeedTestUsers).
package testusers

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/ingogascher/go-service-kit/auth/internal/shared/passwords"
	"github.com/ingogascher/go-service-kit/auth/internal/shared/users"
	"github.com/ingogascher/go-service-kit/tokencheck"
)

// ErrNameTaken: another account has the name of a test user; the error names it.
var ErrNameTaken = errors.New("another account has the name of a test user")

// User is a test user as it has to be; the ID is a UUID in canonical form.
type User struct {
	ID     string
	Name   string
	Role   tokencheck.Role
	Active bool
}

// Result counts the test users a run created and changed.
type Result struct{ Created, Changed int }

// Service restores test users.
type Service struct {
	Users  *users.Store
	Hasher passwords.Hasher
}

// Restore brings the users to the state wanted, all with the password; on an error nothing is written.
func (s *Service) Restore(ctx context.Context, wanted []User, password string) (Result, error) {
	var result Result
	shared := &sharedPassword{hasher: s.Hasher, password: password, matching: map[string]bool{}}
	err := s.Users.DB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// The admins first, as in every change of a user; nobody else changes them or a test user meanwhile.
		admins, err := users.NewUserRepository(tx).LockActiveAdmins(ctx)
		if err != nil {
			return err
		}
		stored, err := s.stored(ctx, tx, wanted)
		if err != nil {
			return err
		}
		for _, want := range wanted {
			was, exists := stored[want.ID]
			if !exists {
				if err := s.create(ctx, tx, want, shared); err != nil {
					return err
				}
				result.Created++
				continue
			}
			changed, err := s.reset(ctx, tx, was, want, shared)
			if err != nil {
				return err
			}
			if changed {
				result.Changed++
			}
		}
		left, err := users.NewUserRepository(tx).LockActiveAdmins(ctx)
		if err == nil && len(admins) > 0 && len(left) == 0 {
			err = users.ErrLastAdmin
		}
		return err
	})
	if err != nil {
		return Result{}, fmt.Errorf("test users: %w", err)
	}
	return result, nil
}

// stored are the test users that exist, by ID; ErrNameTaken if an account with another ID has the name of one.
func (s *Service) stored(ctx context.Context, tx *gorm.DB, wanted []User) (map[string]users.User, error) {
	ids, idOfName := make([]string, 0, len(wanted)), make(map[string]string, len(wanted))
	names := make([]string, 0, len(wanted))
	for _, u := range wanted {
		ids, names, idOfName[strings.ToLower(u.Name)] = append(ids, u.ID), append(names, u.Name), u.ID
	}
	found, err := users.NewUserRepository(tx).Matching(ctx, ids, names)
	if err != nil {
		return nil, err
	}
	byID := make(map[string]users.User, len(found))
	for _, u := range found {
		if id, isTestName := idOfName[strings.ToLower(u.Name)]; isTestName && id != u.ID {
			return nil, fmt.Errorf("%w: %s", ErrNameTaken, strings.ToLower(u.Name))
		}
		byID[u.ID] = u
	}
	return byID, nil
}

// create stores a missing test user.
func (s *Service) create(ctx context.Context, tx *gorm.DB, want User, shared *sharedPassword) error {
	hash, err := shared.hash()
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	u := users.User{ID: want.ID, Name: want.Name, Role: want.Role, Active: want.Active, PasswordHash: hash, CreatedAt: now, UpdatedAt: now}
	if err := users.NewUserRepository(tx).Save(ctx, u); err != nil {
		return err
	}
	return s.Users.RecordChange(ctx, tx, u, users.ChangeCreated)
}

// reset gives an existing test user back what differs and tells whether anything did.
func (s *Service) reset(ctx context.Context, tx *gorm.DB, was users.User, want User, shared *sharedPassword) (bool, error) {
	kinds := changeKinds(was, want)
	samePassword := shared.matches(was.PasswordHash)
	if samePassword && !was.MustChangePassword && was.Name == want.Name && len(kinds) == 0 {
		return false, nil
	}
	hash := was.PasswordHash
	if !samePassword {
		var err error
		if hash, err = shared.hash(); err != nil {
			return false, err
		}
	}
	u := users.User{ID: want.ID, Name: want.Name, Role: want.Role, Active: want.Active, PasswordHash: hash,
		CreatedAt: was.CreatedAt, UpdatedAt: time.Now().UTC()}
	if err := users.NewUserRepository(tx).Save(ctx, u); err != nil {
		return false, err
	}
	if !samePassword || !want.Active {
		if err := users.NewSessionRepository(tx).EndAll(ctx, want.ID, ""); err != nil {
			return false, err
		}
	}
	if len(kinds) == 0 {
		return true, nil
	}
	return true, s.Users.RecordChange(ctx, tx, u, kinds...)
}

// changeKinds are the kinds of the change from the stored to the wanted user that others are told about.
func changeKinds(was users.User, want User) []string {
	var kinds []string
	if was.Role != want.Role {
		kinds = append(kinds, users.ChangeRole)
	}
	switch {
	case was.Active && !want.Active:
		kinds = append(kinds, users.ChangeDeactivated)
	case !was.Active && want.Active:
		kinds = append(kinds, users.ChangeReactivated)
	}
	return kinds
}

// sharedPassword is the password of all test users. Hashing is slow on purpose, so a run hashes it at most once and
// verifies every stored hash once: test users share one hash. That tells only what the project says anyway, that they
// share the password; accounts of people never come through here.
type sharedPassword struct {
	hasher   passwords.Hasher
	password string
	hashed   string
	matching map[string]bool // stored hash → is of the password
}

func (p *sharedPassword) hash() (string, error) {
	if p.hashed != "" {
		return p.hashed, nil
	}
	hashed, err := p.hasher.Hash(p.password)
	p.hashed = hashed
	return hashed, err
}

// matches tells whether the stored hash is one of the password; an unreadable hash is not.
func (p *sharedPassword) matches(stored string) bool {
	match, known := p.matching[stored]
	if !known {
		ok, err := p.hasher.Verify(p.password, stored)
		match = err == nil && ok
		p.matching[stored] = match
	}
	return match
}
