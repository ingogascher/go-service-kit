package integration

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"gorm.io/gorm/clause"

	"github.com/ingogascher/go-service-kit/auth"
	"github.com/ingogascher/go-service-kit/auth/internal/shared/passwords"
	"github.com/ingogascher/go-service-kit/auth/internal/shared/users"
	"github.com/ingogascher/go-service-kit/auth/tests/support"
	"github.com/ingogascher/go-service-kit/messaging"
	"github.com/ingogascher/go-service-kit/tokencheck"
)

const environmentName = "DEPLOYMENT_ENVIRONMENT_NAME"

// The test users of the cases, in the order of the list.
var (
	leiterin = auth.TestUser{ID: "11111111-1111-4111-8111-111111111111", Name: "leiterin", Role: tokencheck.RoleAdmin}
	emil     = auth.TestUser{ID: "22222222-2222-4222-8222-222222222222", Name: "emil", Role: tokencheck.RoleUser, Deactivated: true}
	dora     = auth.TestUser{ID: "33333333-3333-4333-8333-333333333333", Name: "dora", Role: tokencheck.RoleUser}
)

// testUsers is a list of three test users and a large set of 500.
func testUsers() auth.TestUsers {
	return auth.TestUsers{
		Password: "gemeinsam-geheim-2026",
		List:     []auth.TestUser{leiterin, emil, dora},
		Large:    auth.LargeTestSet{Count: 500, NamePrefix: "person-", Role: tokencheck.RoleUser},
	}
}

// seedCommand is SeedTestUsers or SeedLargeTestSet.
type seedCommand func(ctx context.Context, getenv func(string) string, out io.Writer, opts auth.Options) error

// seed runs the command with testUsers in the environment.
func seed(command seedCommand, env map[string]string) error {
	return command(context.Background(), func(k string) string { return env[k] }, io.Discard, auth.Options{TestUsers: testUsers()})
}

// insertTestUsers stores the test users of the list as a run before would have.
func insertTestUsers(t *testing.T, db *support.Database) {
	t.Helper()
	hash, err := passwords.NewArgon2id().Hash(testUsers().Password)
	if err != nil {
		t.Fatalf("given: %v", err)
	}
	for _, u := range testUsers().List {
		support.InsertUser(t, db, users.User{ID: u.ID, Name: u.Name, Role: u.Role, Active: !u.Deactivated, PasswordHash: hash})
	}
}

// changeRoleAndPassword lets an admin change role and password of dora; the events of it are gone.
func changeRoleAndPassword(t *testing.T, a *support.App) {
	t.Helper()
	token := adminToken(t, a)
	for path, body := range map[string]any{
		"/role":     map[string]string{"role": "guest"},
		"/password": map[string]string{"password": "ganz-anders-2026"},
	} {
		if w := a.Do(http.MethodPost, "/auth/users/"+dora.ID+path, body, token, ""); w.Code != http.StatusOK {
			t.Fatalf("given: %s: status %d", path, w.Code)
		}
	}
	everything := clause.Gt{Column: "position", Value: 0}
	if err := a.DB.Table(messaging.OutboxTable).Where(everything).Delete(nil).Error; err != nil {
		t.Fatalf("given: %v", err)
	}
}

// storedText is everything stored in users and event_outbox, without the users whose ID is in except.
func storedText(t *testing.T, db *support.Database, except ...string) string {
	t.Helper()
	var stored, events []map[string]any
	accounts := db.Table("users").Order(clause.OrderByColumn{Column: clause.Column{Name: "id"}})
	if len(except) > 0 {
		accounts = accounts.Not(map[string]any{"id": except})
	}
	if err := accounts.Find(&stored).Error; err != nil {
		t.Fatal(err)
	}
	if len(except) > 0 {
		return fmt.Sprint(stored)
	}
	if err := db.Table(messaging.OutboxTable).Order(clause.OrderByColumn{Column: clause.Column{Name: "position"}}).Find(&events).Error; err != nil {
		t.Fatal(err)
	}
	return fmt.Sprint(stored, events)
}

// checkTestUser: the user is stored as in the list and signs in with the shared password unless deactivated.
func checkTestUser(t *testing.T, a *support.App, u auth.TestUser) {
	t.Helper()
	stored := userByID(t, a, u.ID)
	if stored.Name != u.Name || stored.Role != u.Role || stored.Active == u.Deactivated {
		t.Errorf("%s stored as %s, role %s, active %t", u.Name, stored.Name, stored.Role, stored.Active)
	}
	want := http.StatusOK
	if u.Deactivated {
		want = http.StatusUnauthorized
	}
	if got := a.Login(u.Name, testUsers().Password, "").Code; got != want {
		t.Errorf("%s signs in: status %d, want %d", u.Name, got, want)
	}
}

// 002 TC-019 — the test users are created and restored; every other account stays (S-014, S-015, S-018, S-020).
func TestTC002_019_TestUsersCreatedAndRestored(t *testing.T) {
	cases := []struct {
		name     string
		before   func(t *testing.T, a *support.App)
		wantEvts []userEvent
	}{
		{"none there", func(*testing.T, *support.App) {}, []userEvent{
			{UserID: leiterin.ID, Role: "admin", Status: "active"},
			{UserID: emil.ID, Role: "user", Status: "deactivated"},
			{UserID: dora.ID, Role: "user", Status: "active"},
		}},
		{"all there", func(t *testing.T, a *support.App) { insertTestUsers(t, a.DB) }, nil},
		{"role and password of one changed since", func(t *testing.T, a *support.App) {
			insertTestUsers(t, a.DB)
			changeRoleAndPassword(t, a)
		}, []userEvent{{UserID: dora.ID, Role: "user", Status: "active"}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: the standard users as other accounts; the test users in the state of the case
			a := support.Start(t, support.WithEnv(environmentName, "test"))
			tc.before(t, a)
			testIDs := []string{leiterin.ID, emil.ID, dora.ID}
			others := storedText(t, a.DB, testIDs...)

			// when
			err := seed(auth.SeedTestUsers, a.Env)

			// then
			if err != nil {
				t.Fatalf("test users not restored: %v", err)
			}
			for _, u := range testUsers().List {
				checkTestUser(t, a, u)
			}
			if storedText(t, a.DB, testIDs...) != others {
				t.Error("another account changed")
			}
			if got := userEvents(t, a); !slices.Equal(got, tc.wantEvts) {
				t.Errorf("user events %v, want %v", got, tc.wantEvts)
			}
		})
	}
}

// 002 TC-020 — another account has the name of a test user: nothing is written (S-015).
func TestTC002_020_NameOfATestUserTaken(t *testing.T) {
	// given: another account "Dora"; the list names emil before dora
	env, db, _ := support.Prepare(t, support.WithEnv(environmentName, "test"))
	support.InsertUser(t, db, users.User{ID: uuid.NewString(), Name: "Dora", Role: tokencheck.RoleUser, Active: true, PasswordHash: "kein-hash"})
	before := storedText(t, db)

	// when
	err := seed(auth.SeedTestUsers, env)

	// then
	if err == nil || !strings.Contains(err.Error(), dora.Name) {
		t.Errorf("error %v, want one naming %s", err, dora.Name)
	}
	if storedText(t, db) != before {
		t.Error("the database changed")
	}
}

// 002 TC-020 — the list would take the last active admin away: nothing is written (S-015).
func TestTC002_020_LastAdminStays(t *testing.T) {
	// given: dora, a user in the list, is the only active admin; the list names no admin
	env, db, _ := support.Prepare(t, support.WithoutUsers(), support.WithEnv(environmentName, "test"))
	insertTestUsers(t, db)
	for id, role := range map[string]tokencheck.Role{leiterin.ID: tokencheck.RoleUser, dora.ID: tokencheck.RoleAdmin} {
		u := userByID(t, &support.App{DB: db}, id)
		u.Role = role
		if err := users.NewUserRepository(db.DB).Save(context.Background(), u); err != nil {
			t.Fatalf("given: %v", err)
		}
	}
	before := storedText(t, db)
	list := testUsers()
	list.List = []auth.TestUser{emil, dora}

	// when
	err := auth.SeedTestUsers(context.Background(), func(k string) string { return env[k] }, io.Discard, auth.Options{TestUsers: list})

	// then
	if err == nil {
		t.Error("the last active admin was taken away")
	}
	if storedText(t, db) != before {
		t.Error("the database changed")
	}
}

// 002 TC-021 — the large set are exactly 500 further users, also after a second run (S-016).
func TestTC002_021_LargeSet(t *testing.T) {
	cases := []struct {
		name  string
		there bool
	}{
		{"none there", false},
		{"all there", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: the standard users; the large set as in the case
			a := support.Start(t, support.WithEnv(environmentName, "test"))
			others := userCount(t, a)
			if tc.there {
				if err := seed(auth.SeedLargeTestSet, a.Env); err != nil {
					t.Fatalf("given: %v", err)
				}
			}

			// when
			err := seed(auth.SeedLargeTestSet, a.Env)

			// then
			if err != nil {
				t.Fatalf("large set not restored: %v", err)
			}
			if got := userCount(t, a) - others; got != 500 {
				t.Errorf("%d further users, want 500", got)
			}
		})
	}
}

// 002 TC-022 — test users only in the environments dev and test (S-017).
func TestTC002_022_OnlyInDevAndTest(t *testing.T) {
	cases := []struct {
		name        string
		environment string
		stack       string // what the container says about itself
		command     seedCommand
		wantUsers   int // 0: refused
	}{
		{"dev", "dev", "dev", auth.SeedTestUsers, 3},
		{"test", "test", "test", auth.SeedTestUsers, 3},
		{"prod", "prod", "prod", auth.SeedTestUsers, 0},
		{"not named", "", "test", auth.SeedTestUsers, 0},
		{"large set in prod", "prod", "prod", auth.SeedLargeTestSet, 0},
		{"dev on a stack that is prod", "dev", "prod", auth.SeedTestUsers, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: a database without users; the environment of the case
			env, db, _ := support.Prepare(t, support.WithoutUsers(), support.WithEnv(environmentName, tc.environment),
				support.WithEnv("OTEL_RESOURCE_ATTRIBUTES", "service.version=test,deployment.environment.name="+tc.stack))
			before := storedText(t, db)

			// when
			err := seed(tc.command, env)

			// then
			if tc.wantUsers == 0 {
				if err == nil || !strings.Contains(err.Error(), environmentName) {
					t.Errorf("error %v, want one naming %s", err, environmentName)
				}
				if storedText(t, db) != before {
					t.Error("the database changed")
				}
				return
			}
			if err != nil {
				t.Fatalf("refused: %v", err)
			}
			if got := userCount(t, &support.App{DB: db}); got != tc.wantUsers {
				t.Errorf("%d users, want %d", got, tc.wantUsers)
			}
		})
	}
}
