package auth

import (
	"context"
	"errors"
	"fmt"

	"github.com/ingogascher/go-service-kit/auth/internal/shared/passwords"
	"github.com/ingogascher/go-service-kit/auth/internal/shared/tokens"
	"github.com/ingogascher/go-service-kit/auth/internal/shared/users"
	"github.com/ingogascher/go-service-kit/database"
	"github.com/ingogascher/go-service-kit/tokencheck"
)

// Options are the extension points of a project (README); zero values mean the defaults.
type Options struct {
	// Roles is the role set of the project (nil: admin, user, guest); it must contain admin.
	Roles []tokencheck.Role
	// PasswordRule is checked in addition to the password rules (12 to 128 characters, not the name); nil: none.
	PasswordRule PasswordRule
	// Claims are the own claims of the project in every token; zero: none.
	Claims Claims
	// OnUserChange is called in the transaction of every change of a user that sends the user event; nil: none.
	OnUserChange UserChangeHook
	// Migrations are the project's own migrations, applied in their order after the module's with their own bookkeeping;
	// nil: none.
	Migrations []database.Migration
	// Lifetimes of tokens and sessions; a zero field takes the environment or its default (Lifetimes).
	Lifetimes Lifetimes
	// Hasher hashes and verifies passwords (default Argon2id).
	Hasher Hasher
	// TestUsers are the test users of the project for the commands seed and seed-large; zero: none.
	TestUsers TestUsers
}

// Lifetimes are the lifetime of a token, the idle timeout and the maximum age of a session (tokencheck.Lifetimes): a
// zero field takes the environment or its default, a negative one is an error. The gateway needs the same idle timeout
// (gateway.Project.Lifetimes or the common variable AUTH_IDLE_TIMEOUT).
type Lifetimes = tokencheck.Lifetimes

// Hasher hashes passwords and verifies a password against a stored hash.
type Hasher = passwords.Hasher

// PasswordRule returns the reason of a violation (a–z and "_", starting with a letter; otherwise the answer names
// password_rule), "" if the password is valid.
type PasswordRule = passwords.Rule

// DB is the database of the auth service with the ORM as a hook or a claim source sees it.
type DB = users.DB

// UserChange is a change of a user as the hook sees it: ID, kind (ChangeCreated …), role and status.
type UserChange = users.Change

// UserChangeHook runs in the transaction of the change, before the user event is stored; an error undoes the change
// (answer 500, no event). What it writes to the database of the auth service is undone with the change.
type UserChangeHook = users.Hook

// The kinds of a change in UserChange.
const (
	ChangeCreated     = users.ChangeCreated
	ChangeRole        = users.ChangeRole
	ChangeDeactivated = users.ChangeDeactivated
	ChangeReactivated = users.ChangeReactivated
)

// Claims are the own claims of a project: their names, and the values for a user at the moment a token is issued
// (sign-in and every renewal). Values for names not listed are left out; an error answers 503.
type Claims struct {
	Names  []string
	Values func(ctx context.Context, db DB, userID string) (map[string]any, error)
}

// RoleSet is the role set of the options: Roles, or admin, user, guest without.
func (o Options) RoleSet() []tokencheck.Role {
	return tokencheck.Config{Roles: o.Roles}.RoleSet()
}

// Validate checks the options: the role set (role names, none twice, admin in it), the names of the own claims (none of
// the fixed claims of the token) and the lifetimes (none negative). The error names the role, the claim or the field.
func (o Options) Validate() error {
	if err := tokencheck.CheckRoles(o.Roles); err != nil {
		return err
	}
	if !tokencheck.InSet(tokencheck.RoleAdmin, o.RoleSet()) {
		return fmt.Errorf("auth: the role set needs the role %q (user management)", tokencheck.RoleAdmin)
	}
	for _, name := range o.Claims.Names {
		if tokencheck.FixedClaim(name) {
			return fmt.Errorf("auth: own claim %q has the name of a fixed claim", name)
		}
	}
	if len(o.Claims.Names) > 0 && o.Claims.Values == nil {
		return errors.New("auth: own claims named without Claims.Values")
	}
	if err := o.Lifetimes.Check(); err != nil {
		return fmt.Errorf("auth: %w", err)
	}
	return nil
}

// hasher is Hasher, or Argon2id without.
func (o Options) hasher() Hasher {
	if o.Hasher == nil {
		return passwords.NewArgon2id()
	}
	return o.Hasher
}

// claimSource delivers the named own claims from Claims.Values on the database; nil without names.
func (o Options) claimSource(db DB) tokens.ClaimSource {
	if len(o.Claims.Names) == 0 {
		return nil
	}
	return func(ctx context.Context, userID string) (map[string]any, error) {
		values, err := o.Claims.Values(ctx, db.WithContext(ctx), userID)
		if err != nil {
			return nil, err
		}
		out := make(map[string]any, len(o.Claims.Names))
		for _, name := range o.Claims.Names {
			if v, ok := values[name]; ok {
				out[name] = v
			}
		}
		return out, nil
	}
}

// SessionLifetimes are the lifetimes the service runs with: each field of Options.Lifetimes, else the environment, else
// the default. A value that is not positive is an error naming the field or the variable.
func (o Options) SessionLifetimes(getenv func(string) string) (Lifetimes, error) {
	l, err := o.Lifetimes.Resolve(getenv)
	if err != nil {
		return l, fmt.Errorf("auth: %w", err)
	}
	return l, nil
}
