package auth

import (
	"context"
	"errors"
	"io"

	"github.com/ingogascher/go-service-kit/tokencheck"
)

// TestUsers are the test users a project gives its auth service for development: a list with fixed IDs, a generated
// large set, and the password all of them share. They exist only after SeedTestUsers or SeedLargeTestSet.
type TestUsers struct {
	// Password of every test user; it follows the password rules and never has to be changed.
	Password string
	List     []TestUser
	Large    LargeTestSet
}

// TestUser is a test user of the list.
type TestUser struct {
	ID          string // UUID, the same in every run
	Name        string
	Role        tokencheck.Role
	Deactivated bool
}

// LargeTestSet describes generated test users: Count users named NamePrefix with a number, all active and of one role.
type LargeTestSet struct {
	Count      int
	NamePrefix string
	Role       tokencheck.Role
}

var errNotImplemented = errors.New("not implemented")

// SeedTestUsers restores the list of opts.TestUsers (command seed).
func SeedTestUsers(_ context.Context, _ func(string) string, _ io.Writer, _ Options) error {
	return errNotImplemented
}

// SeedLargeTestSet restores the large set of opts.TestUsers (command seed-large).
func SeedLargeTestSet(_ context.Context, _ func(string) string, _ io.Writer, _ Options) error {
	return errNotImplemented
}
