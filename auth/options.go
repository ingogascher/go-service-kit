package auth

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"time"

	"github.com/ingogascher/go-service-kit/auth/internal/shared/passwords"
	"github.com/ingogascher/go-service-kit/auth/internal/shared/tokens"
	"github.com/ingogascher/go-service-kit/auth/internal/shared/users"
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
	// Migrations are the project's own migrations (NNNN_name.sql at the root), applied after the module's with their
	// own bookkeeping; nil: none.
	Migrations fs.FS
	// Lifetimes of tokens and sessions; a zero field takes the environment or its default (Lifetimes).
	Lifetimes Lifetimes
	// Hasher hashes and verifies passwords (default Argon2id).
	Hasher Hasher
}

// Lifetimes are the lifetime of a token, the idle timeout and the maximum age of a session. A zero field takes the
// value of the environment (AUTH_TOKEN_TTL, AUTH_IDLE_TIMEOUT, AUTH_SESSION_MAX_AGE; templates set these) or else its
// default (30m, 60m, 168h); a negative one is an error.
type Lifetimes struct {
	TokenTTL      time.Duration
	IdleTimeout   time.Duration
	SessionMaxAge time.Duration
}

// Hasher hashes passwords and verifies a password against a stored hash.
type Hasher = passwords.Hasher

// PasswordRule returns the reason of a violation (a–z and "_", starting with a letter; otherwise the answer names
// password_rule), "" if the password is valid.
type PasswordRule = passwords.Rule

// DB is the database of the auth service as a hook or a claim source sees it.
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
	return o.Lifetimes.check()
}

// claimSource delivers the named own claims from Claims.Values on the pool; nil without names.
func (o Options) claimSource(db DB) tokens.ClaimSource {
	if len(o.Claims.Names) == 0 {
		return nil
	}
	return func(ctx context.Context, userID string) (map[string]any, error) {
		values, err := o.Claims.Values(ctx, db, userID)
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
	r := reader{getenv: getenv}
	env := Lifetimes{
		TokenTTL:      r.duration("AUTH_TOKEN_TTL", 30*time.Minute),
		IdleTimeout:   r.duration("AUTH_IDLE_TIMEOUT", 60*time.Minute),
		SessionMaxAge: r.duration("AUTH_SESSION_MAX_AGE", 7*24*time.Hour),
	}
	pick := func(code, fromEnv time.Duration) time.Duration {
		if code != 0 {
			return code
		}
		return fromEnv
	}
	out := Lifetimes{
		TokenTTL:      pick(o.Lifetimes.TokenTTL, env.TokenTTL),
		IdleTimeout:   pick(o.Lifetimes.IdleTimeout, env.IdleTimeout),
		SessionMaxAge: pick(o.Lifetimes.SessionMaxAge, env.SessionMaxAge),
	}
	return out, errors.Join(append(r.errs, o.Lifetimes.check())...)
}

// check: no lifetime of the options is negative; the error names the field.
func (l Lifetimes) check() error {
	for _, f := range []struct {
		name string
		d    time.Duration
	}{{"TokenTTL", l.TokenTTL}, {"IdleTimeout", l.IdleTimeout}, {"SessionMaxAge", l.SessionMaxAge}} {
		if f.d < 0 {
			return fmt.Errorf("auth: Lifetimes.%s must be positive, is %s", f.name, f.d)
		}
	}
	return nil
}
