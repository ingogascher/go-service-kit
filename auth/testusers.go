package auth

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"github.com/ingogascher/go-service-kit/auth/internal/features/testusers"
	"github.com/ingogascher/go-service-kit/auth/internal/shared/passwords"
	"github.com/ingogascher/go-service-kit/auth/internal/shared/users"
	"github.com/ingogascher/go-service-kit/database"
	"github.com/ingogascher/go-service-kit/messaging"
	"github.com/ingogascher/go-service-kit/observability"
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

// environmentVariable names the environment of the stack; test users exist only in seedEnvironments.
const environmentVariable = "DEPLOYMENT_ENVIRONMENT_NAME"

var seedEnvironments = []string{"dev", "test"}

// checkSeedEnvironment refuses every environment but seedEnvironments, told twice: by environmentVariable, given to the
// command, and by the resource attributes, which the container has from its stack. A command started with the wrong
// variable so writes nothing in production.
func checkSeedEnvironment(getenv func(string) string) error {
	environment := getenv(environmentVariable)
	if !slices.Contains(seedEnvironments, environment) {
		return fmt.Errorf("test users only in the environments %s: %s is %q", strings.Join(seedEnvironments, " and "), environmentVariable, environment)
	}
	service, err := observability.ServiceFromEnv(getenv)
	if err != nil {
		return err
	}
	if service.Environment != environment {
		return fmt.Errorf("test users not restored: %s is %q, but the stack is %q", environmentVariable, environment, service.Environment)
	}
	return nil
}

// SeedTestUsers restores the list of opts.TestUsers (command seed): missing ones are created, changed ones get back
// name, role, status and password, all in one transaction; every other account stays. An environment other than dev or
// test, an invalid list, an account that has the name of a test user or a list that would leave no active admin is an
// error, and nothing is written. The running auth service sends the events.
func SeedTestUsers(ctx context.Context, getenv func(string) string, out io.Writer, opts Options) error {
	return seedTestUsers(ctx, getenv, out, opts, opts.TestUsers.List)
}

// SeedLargeTestSet restores the large set of opts.TestUsers (command seed-large) like SeedTestUsers the list.
func SeedLargeTestSet(ctx context.Context, getenv func(string) string, out io.Writer, opts Options) error {
	return seedTestUsers(ctx, getenv, out, opts, opts.TestUsers.Large.users())
}

func seedTestUsers(ctx context.Context, getenv func(string) string, out io.Writer, opts Options, list []TestUser) error {
	if err := checkSeedEnvironment(getenv); err != nil {
		return err
	}
	if err := opts.Validate(); err != nil {
		return err
	}
	wanted, err := opts.checkedTestUsers(list)
	if err != nil {
		return err
	}
	db, logger, err := openForCommand(ctx, getenv, out)
	if err != nil {
		return err
	}
	defer func() { _ = database.Close(db) }()
	// Without a connection to RabbitMQ: the events are stored here and sent by the running service.
	store := users.NewStore(db, messaging.NewOutbox(db, nil), opts.OnUserChange)
	service := testusers.Service{Users: store, Hasher: opts.hasher()}
	result, err := service.Restore(ctx, wanted, opts.TestUsers.Password)
	if err != nil {
		logged := err
		if errors.Is(err, testusers.ErrNameTaken) {
			logged = testusers.ErrNameTaken // the name is for the person at the command, not for the log
		}
		observability.Error(ctx, logger, "test users not restored", logged)
		return err
	}
	logger.InfoContext(ctx, "test users restored", "event.name", "auth.test_users_restored",
		"created", result.Created, "changed", result.Changed, "unchanged", len(wanted)-result.Created-result.Changed)
	return nil
}

// checkedTestUsers checks the list like the user management a new user, and that no ID or name is in it twice.
func (o Options) checkedTestUsers(list []TestUser) ([]testusers.User, error) {
	if len(list) == 0 {
		return nil, errors.New("auth: Options.TestUsers names no test users for this command")
	}
	wanted := make([]testusers.User, 0, len(list))
	seen := make(map[string]bool, 2*len(list))
	for _, u := range list {
		id, err := uuid.Parse(u.ID)
		if err != nil {
			return nil, fmt.Errorf("auth: test user %q: ID %q is not a UUID", u.Name, u.ID)
		}
		if err := users.CheckName(u.Name); err != nil {
			return nil, fmt.Errorf("auth: test user %q: %w", u.Name, err)
		}
		if !tokencheck.InSet(u.Role, o.RoleSet()) {
			return nil, fmt.Errorf("auth: test user %q: the role %q is not in the role set", u.Name, u.Role)
		}
		if err := passwords.Check(o.PasswordRule, u.Name, o.TestUsers.Password); err != nil {
			return nil, fmt.Errorf("auth: test user %q: %w", u.Name, err)
		}
		name := strings.ToLower(u.Name)
		if seen[id.String()] || seen[name] {
			return nil, fmt.Errorf("auth: test user %q: ID or name twice in the list", u.Name)
		}
		seen[id.String()], seen[name] = true, true
		wanted = append(wanted, testusers.User{ID: id.String(), Name: u.Name, Role: u.Role, Active: !u.Deactivated})
	}
	return wanted, nil
}

// largeSetNamespace makes the IDs of the large set: the same name has the same ID in every run.
var largeSetNamespace = uuid.MustParse("5b0c3c0e-6f0a-4d51-9a57-0d6a3f1f7c22")

// users are the generated test users: the numbers start at 1 and have as many digits as the last one.
func (s LargeTestSet) users() []TestUser {
	digits := len(strconv.Itoa(s.Count))
	out := make([]TestUser, 0, max(0, s.Count))
	for i := range s.Count {
		name := fmt.Sprintf("%s%0*d", s.NamePrefix, digits, i+1)
		out = append(out, TestUser{ID: uuid.NewSHA1(largeSetNamespace, []byte(name)).String(), Name: name, Role: s.Role})
	}
	return out
}
