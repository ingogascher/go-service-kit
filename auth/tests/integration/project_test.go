package integration

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/ingogascher/go-service-kit/tokencheck"
	"github.com/ingogascher/go-service-kit/tokencheck/tokentest"

	"github.com/ingogascher/go-service-kit/auth"
	"github.com/ingogascher/go-service-kit/auth/tests/support"
)

// testProject builds the service with the parts of the test project the test uses.
func testProject(parts func(project auth.Options, o *auth.Options)) support.Option {
	return support.WithOptions(func(o *auth.Options) { parts(support.TestProject(), o) })
}

// withRoles: the role set of the test project (and its tables).
func withRoles(extra ...tokencheck.Role) support.Option {
	return testProject(func(p auth.Options, o *auth.Options) {
		o.Roles = append(p.Roles, extra...)
		o.Migrations = p.Migrations
	})
}

// outboxCount counts the stored events.
func outboxCount(t *testing.T, a *support.App) int {
	t.Helper()
	return len(a.StoredEvents(t))
}

// roleInList is the role of the user with the name in the user list ("" not listed).
func roleInList(t *testing.T, a *support.App, token, name string) string {
	t.Helper()
	w := a.Do(http.MethodGet, "/auth/users", nil, token, "")
	if w.Code != http.StatusOK {
		t.Fatalf("user list: %d", w.Code)
	}
	list, _ := support.Body(t, w)["users"].([]any)
	for _, entry := range list {
		if u, _ := entry.(map[string]any); u["name"] == name {
			role, _ := u["role"].(string)
			return role
		}
	}
	return ""
}

// 012 TC-016 — users with roles of the set (S-024, S-025).
func TestTC012_016_UsersWithRolesOfTheSet(t *testing.T) {
	cases := []struct {
		name       string
		role       string
		wantStatus int
	}{
		{"editor", "editor", http.StatusCreated},
		{"guest (not in the set)", "guest", http.StatusUnprocessableEntity},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: the service with the role set of the test project, signed in as admin
			a := support.Start(t, withRoles())
			token := adminToken(t, a)
			events := outboxCount(t, a)

			// when: admin creates clara with the role
			w := a.Do(http.MethodPost, "/auth/users", map[string]string{"name": "clara", "role": tc.role, "password": claraSecret}, token, "")

			// then
			if w.Code != tc.wantStatus {
				t.Fatalf("status %d, want %d: %s", w.Code, tc.wantStatus, w.Body)
			}
			if tc.wantStatus == http.StatusCreated {
				if got := roleInList(t, a, token, "clara"); got != tc.role {
					t.Fatalf("clara listed with role %q, want %q", got, tc.role)
				}
				return
			}
			if support.Body(t, w)["reason"] == nil {
				t.Fatalf("422 without reason: %s", w.Body)
			}
			if got := roleInList(t, a, token, "clara"); got != "" {
				t.Fatalf("clara was created with %q", got)
			}
			if outboxCount(t, a) != events {
				t.Fatal("an event was stored")
			}
		})
	}
}

// 012 TC-018 — a role in the database outside the set (S-027).
func TestTC012_018_RoleInTheDatabaseOutsideTheSet(t *testing.T) {
	cases := []struct {
		name      string
		roles     []tokencheck.Role
		wantStart bool
	}{
		{"admin, user, guest", []tokencheck.Role{tokencheck.RoleAdmin, tokencheck.RoleUser, tokencheck.RoleGuest}, true},
		{"admin, user, editor", []tokencheck.Role{tokencheck.RoleAdmin, tokencheck.RoleUser, support.RoleEditor}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: the disposable database with the standard users (roles admin, user, guest); the role set of the case
			pool := support.ResetDatabase(t)
			support.SeedStandardUsers(t, pool)
			env, _, opts := support.Prepare(t, support.OnDatabase(pool))
			opts.Roles = tc.roles

			// when: the service starts
			a, err := auth.New(context.Background(), func(k string) string { return env[k] }, discard(), opts)

			// then
			if a != nil {
				a.Close()
			}
			if tc.wantStart {
				if err != nil {
					t.Fatalf("does not start: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), "guest") {
				t.Fatalf("error %v, want one naming guest", err)
			}
			if strings.Contains(err.Error(), tokentest.Gast.Name) {
				t.Fatalf("error names the user: %v", err)
			}
		})
	}
}

// 012 TC-020 — the own password rule at a route and for the first admin (S-028).
func TestTC012_020_OwnPasswordRuleAtRouteAndFirstAdmin(t *testing.T) {
	rule := testProject(func(p auth.Options, o *auth.Options) { o.PasswordRule = p.PasswordRule })
	const password = "ohneziffernlang"
	t.Run("anna changes her password", func(t *testing.T) {
		// given: the service with the password rule of the test project; standard users, anna signed in
		a := support.Start(t, rule)
		before := passwordHash(t, a, tokentest.Anna.ID)

		// when: anna changes her password to one without a digit
		w := a.Do(http.MethodPost, "/auth/password", map[string]string{"current_password": tokentest.Anna.Secret, "new_password": password}, support.StandardToken(), "")

		// then
		if w.Code != http.StatusUnprocessableEntity || support.Body(t, w)["reason"] != "needs_digit" {
			t.Fatalf("status %d %s, want 422 needs_digit", w.Code, w.Body)
		}
		if passwordHash(t, a, tokentest.Anna.ID) != before {
			t.Fatal("the password changed")
		}
	})
	t.Run("first admin from the environment", func(t *testing.T) {
		// given: an empty database, the first admin from the environment with a password without a digit
		env, _, opts := support.Prepare(t, rule, support.WithoutUsers(),
			support.WithEnv("AUTH_INITIAL_ADMIN_NAME", "chefin"), support.WithEnv("AUTH_INITIAL_ADMIN_PASSWORD", password))

		// when: the service starts
		a, err := auth.New(context.Background(), func(k string) string { return env[k] }, discard(), opts)

		// then
		if a != nil {
			a.Close()
		}
		if err == nil || !strings.Contains(err.Error(), "needs_digit") {
			t.Fatalf("error %v, want one naming needs_digit", err)
		}
	})
}

// 012 TC-022 — own claims in the token (S-030).
func TestTC012_022_OwnClaimsInTheToken(t *testing.T) {
	fixed := []string{"sub", "sid", "name", "role", "iss", "iat", "exp"}
	cases := []struct {
		name      string
		names     []string // claims named by the project
		delivers  []string // claims the project delivers
		tenant    string   // anna's tenant before the action
		changedTo string   // anna's tenant after the sign-in ("" unchanged); the action is then a renewal
		want      map[string]any
	}{
		{"none named", nil, nil, "nord", "", map[string]any{}},
		{"tenant at sign-in", []string{"tenant"}, []string{"tenant"}, "nord", "", map[string]any{"tenant": "nord"}},
		{"tenant at renewal", []string{"tenant"}, []string{"tenant"}, "nord", "sued", map[string]any{"tenant": "sued"}},
		{"plan not named", []string{"tenant"}, []string{"tenant", "plan"}, "nord", "", map[string]any{"tenant": "nord"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: the service with the claims of the case; anna's tenant in the table of the test project
			a := support.Start(t, testProject(func(p auth.Options, o *auth.Options) {
				o.Migrations = p.Migrations
				if tc.names != nil {
					o.Claims = auth.Claims{Names: tc.names, Values: deliver(tc.delivers)}
				}
			}))
			support.SetTenant(t, a.Pool, tokentest.Anna.ID, tc.tenant)
			if tc.changedTo != "" {
				support.SetTenant(t, a.Pool, tokentest.Anna.ID, tc.changedTo)
			}

			// when: anna signs in, or renews in her open session
			var w *httptest.ResponseRecorder
			if tc.changedTo != "" {
				w = a.Refresh(support.StandardToken())
			} else {
				w = a.Login("anna", tokentest.Anna.Secret, "")
			}

			// then
			token := support.IssuedToken(w)
			if w.Code != http.StatusOK || token == "" {
				t.Fatalf("status %d, no token: %s", w.Code, w.Body)
			}
			claims := support.Claims(t, token)
			for name, value := range claims {
				if !slices.Contains(fixed, name) && tc.want[name] != value {
					t.Fatalf("claim %s = %v, want %v", name, value, tc.want[name])
				}
			}
			for name, value := range tc.want {
				if claims[name] != value {
					t.Fatalf("claim %s = %v, want %v", name, claims[name], value)
				}
			}
		})
	}
}

// deliver is a claim source that delivers the tenant of the test project and "pro" for plan, for the names given.
func deliver(names []string) func(context.Context, auth.DB, string) (map[string]any, error) {
	return func(ctx context.Context, d auth.DB, userID string) (map[string]any, error) {
		values, err := support.TenantOf(ctx, d, userID)
		if slices.Contains(names, "plan") {
			values["plan"] = "pro"
		}
		return values, err
	}
}

// 012 TC-024 — the values of the claims cannot be delivered (S-031).
func TestTC012_024_ClaimValuesNotDeliverable(t *testing.T) {
	failing := testProject(func(_ auth.Options, o *auth.Options) {
		o.Claims = auth.Claims{Names: []string{"tenant"}, Values: func(context.Context, auth.DB, string) (map[string]any, error) {
			return nil, errors.New("tenant store down")
		}}
	})
	t.Run("anna signs in", func(t *testing.T) {
		// given: the service with claim tenant whose delivery fails for anna
		a := support.Start(t, failing)
		before := sessionCount(t, a, tokentest.Anna.ID)

		// when
		w := a.Login("anna", tokentest.Anna.Secret, "")

		// then
		if w.Code != http.StatusServiceUnavailable {
			t.Fatalf("status %d, want 503", w.Code)
		}
		if sessionCount(t, a, tokentest.Anna.ID) != before {
			t.Fatal("a session began")
		}
		if countedAsFailure(a) {
			t.Fatal("the failed delivery counted as a failed attempt of the login brake")
		}
	})
	t.Run("anna renews", func(t *testing.T) {
		// given: the service with claim tenant whose delivery fails for anna; anna's open session
		a := support.Start(t, failing)

		// when
		w := a.Refresh(support.StandardToken())

		// then
		if w.Code != http.StatusServiceUnavailable {
			t.Fatalf("status %d, want 503", w.Code)
		}
		if !sessionOpen(t, a, tokentest.AnnaSession) {
			t.Fatal("anna's session was ended")
		}
	})
}

// 056 TC-003 (ersetzt 012 TC-026) — login and renewal answer with token and expiry next to the identity; no answer names
// own claims (S-005).
func TestTC056_003_AnswersWithoutOwnClaims(t *testing.T) {
	cases := []struct {
		name   string
		answer func(a *support.App) *http.Response
		want   []string
	}{
		{"sign-in", func(a *support.App) *http.Response { return a.Login("anna", tokentest.Anna.Secret, "").Result() }, signedInFields},
		{"renewal", func(a *support.App) *http.Response { return a.Refresh(support.StandardToken()).Result() }, signedInFields},
		{"own user", func(a *support.App) *http.Response {
			return a.Do(http.MethodGet, "/auth/me", nil, support.StandardToken(), "").Result()
		}, []string{"must_change_password", "name", "role", "user_id"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: the service with claim tenant (test project); anna
			a := support.Start(t, testProject(func(p auth.Options, o *auth.Options) {
				o.Claims, o.Migrations = p.Claims, p.Migrations
			}))
			support.SetTenant(t, a.Pool, tokentest.Anna.ID, "nord")

			// when
			resp := tc.answer(a) //nolint:bodyclose // the body of a recorded response needs no close

			// then
			var body map[string]any
			if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
				t.Fatalf("status %d: %v", resp.StatusCode, err)
			}
			keys := make([]string, 0, len(body))
			for k := range body {
				keys = append(keys, k)
			}
			slices.Sort(keys)
			if !slices.Equal(keys, tc.want) {
				t.Fatalf("fields %v, want %v", keys, tc.want)
			}
		})
	}
}

// 012 TC-027 — the hook is called on a change of a user (S-034).
func TestTC012_027_HookOnUserChange(t *testing.T) {
	cases := []struct {
		name   string
		change func(a *support.App, token string) int
		want   func(a *support.App) []support.HookCall
	}{
		{"admin creates clara as editor", func(a *support.App, token string) int {
			return a.Do(http.MethodPost, "/auth/users", map[string]string{"name": "clara", "role": "editor", "password": claraSecret}, token, "").Code
		}, func(a *support.App) []support.HookCall {
			return []support.HookCall{{UserID: userID(a, "clara"), Kind: auth.ChangeCreated, Role: "editor", Status: "active"}}
		}},
		{"admin reactivates bernd", func(a *support.App, token string) int {
			return a.Do(http.MethodPost, "/auth/users/"+tokentest.Bernd.ID+"/reactivate", nil, token, "").Code
		}, func(*support.App) []support.HookCall {
			return []support.HookCall{{UserID: tokentest.Bernd.ID, Kind: auth.ChangeReactivated, Role: "user", Status: "active"}}
		}},
		{"admin deactivates himself as last admin (409)", func(a *support.App, token string) int {
			return a.Do(http.MethodPost, "/auth/users/"+tokentest.Admin.ID+"/deactivate", nil, token, "").Code
		}, func(*support.App) []support.HookCall { return nil }},
		{"admin creates clara with a short password (422)", func(a *support.App, token string) int {
			return a.Do(http.MethodPost, "/auth/users", map[string]string{"name": "clara", "role": "editor", "password": "kurz1"}, token, "").Code
		}, func(*support.App) []support.HookCall { return nil }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: the service with the hook (and role set) of the test project, signed in as admin
			a := support.Start(t, testProject(func(p auth.Options, o *auth.Options) {
				o.OnUserChange, o.Roles, o.Migrations = p.OnUserChange, p.Roles, p.Migrations
			}))
			token := adminToken(t, a)

			// when
			tc.change(a, token)

			// then
			if got, want := support.HookCalls(t, a.Pool), tc.want(a); !slices.Equal(got, want) {
				t.Fatalf("hook calls %v, want %v", got, want)
			}
		})
	}
}

// 012 TC-028 — the hook reports an error, or the change fails after it (S-035).
func TestTC012_028_HookFailsOrChangeFailsAfterIt(t *testing.T) {
	failingHook := func(ctx context.Context, d auth.DB, c auth.UserChange) error {
		if err := support.RecordHookCall(ctx, d, c); err != nil {
			return err
		}
		return errors.New("profile store refused")
	}
	t.Run("hook reports an error", func(t *testing.T) {
		// given: a hook that writes its row and reports an error, signed in as admin
		a := support.Start(t, testProject(func(p auth.Options, o *auth.Options) { o.OnUserChange, o.Migrations = failingHook, p.Migrations }))
		token := adminToken(t, a)
		events := outboxCount(t, a)

		// when: admin creates clara
		w := a.Do(http.MethodPost, "/auth/users", map[string]string{"name": "clara", "role": "user", "password": claraSecret}, token, "")

		// then
		if w.Code != http.StatusInternalServerError {
			t.Fatalf("status %d, want 500", w.Code)
		}
		if userID(a, "clara") != "" || len(support.HookCalls(t, a.Pool)) != 0 || outboxCount(t, a) != events {
			t.Fatal("clara, a row of the hook or an event stayed")
		}
	})
	t.Run("hook reports a unique violation of its own table", hookReportsUniqueViolation)
	t.Run("change fails after the hook", func(t *testing.T) {
		// given: the hook of the test project succeeds; a rule that only takes hold at the end of the transaction
		// refuses every new user (test fixture), signed in as admin
		a := support.Start(t, testProject(func(p auth.Options, o *auth.Options) { o.OnUserChange, o.Migrations = p.OnUserChange, p.Migrations }))
		refuseNewUsersAtCommit(t, a)
		token := adminToken(t, a)
		events := outboxCount(t, a)

		// when: admin creates clara
		w := a.Do(http.MethodPost, "/auth/users", map[string]string{"name": "clara", "role": "user", "password": claraSecret}, token, "")

		// then
		if w.Code < 400 {
			t.Fatalf("status %d, want an error", w.Code)
		}
		if userID(a, "clara") != "" || len(support.HookCalls(t, a.Pool)) != 0 || outboxCount(t, a) != events {
			t.Fatal("clara, a row of the hook or an event stayed")
		}
	})
	t.Run("first admin at the start", func(t *testing.T) {
		// given: the hook reports an error; an empty database, the first admin from the environment
		env, pool, opts := support.Prepare(t, support.WithoutUsers(),
			testProject(func(p auth.Options, o *auth.Options) { o.OnUserChange, o.Migrations = failingHook, p.Migrations }),
			support.WithEnv("AUTH_INITIAL_ADMIN_NAME", "chefin"), support.WithEnv("AUTH_INITIAL_ADMIN_PASSWORD", "chefin-geheim-2026"))

		// when: the service starts
		a, err := auth.New(context.Background(), func(k string) string { return env[k] }, discard(), opts)

		// then
		if a != nil {
			a.Close()
		}
		if err == nil || !strings.Contains(err.Error(), "profile store refused") {
			t.Fatalf("error %v, want the error of the hook", err)
		}
		var n int
		if err := pool.QueryRow(context.Background(), "SELECT count(*) FROM users").Scan(&n); err != nil || n != 0 {
			t.Fatalf("%d users (%v), want none", n, err)
		}
	})
}

// hookReportsUniqueViolation is the case of TC-028 where the hook reports a unique violation of its own table: it is
// an error of the hook (500 internal_error), never a taken name.
func hookReportsUniqueViolation(t *testing.T) {
	// given: a hook that writes the tenant row of the user twice (unique violation in testprojekt_tenants), signed
	// in as admin
	duplicateHook := func(ctx context.Context, d auth.DB, c auth.UserChange) error {
		for range 2 {
			if _, err := d.Exec(ctx, "INSERT INTO testprojekt_tenants (user_id, tenant) VALUES ($1, 'nord')", c.UserID); err != nil {
				return err
			}
		}
		return nil
	}
	a := support.Start(t, testProject(func(p auth.Options, o *auth.Options) { o.OnUserChange, o.Migrations = duplicateHook, p.Migrations }))
	token := adminToken(t, a)
	events := outboxCount(t, a)

	// when: admin creates clara
	w := a.Do(http.MethodPost, "/auth/users", map[string]string{"name": "clara", "role": "user", "password": claraSecret}, token, "")

	// then
	if w.Code != http.StatusInternalServerError || !strings.Contains(w.Body.String(), "internal_error") {
		t.Fatalf("answer %d %s, want 500 internal_error", w.Code, w.Body)
	}
	if userID(a, "clara") != "" || outboxCount(t, a) != events {
		t.Fatal("clara or an event stayed")
	}
}

// 012 TC-052 — a database from before the switch takes a new role (S-039, S-025).
func TestTC012_052_OldDatabaseTakesANewRole(t *testing.T) {
	// given: the old database after the migration step of TC-030; the role set of the test project with guest, signed
	// in as admin
	pool := oldDatabaseMigrated(t)
	a := support.Start(t, support.OnDatabase(pool), withRoles(tokencheck.RoleGuest))
	token := adminToken(t, a)

	// when: admin creates clara as editor
	w := a.Do(http.MethodPost, "/auth/users", map[string]string{"name": "clara", "role": "editor", "password": claraSecret}, token, "")

	// then
	if w.Code != http.StatusCreated {
		t.Fatalf("status %d, want 201: %s", w.Code, w.Body)
	}
	if got := roleInList(t, a, token, "clara"); got != "editor" {
		t.Fatalf("clara listed with %q, want editor", got)
	}
}

// countedAsFailure tells whether the login brake holds one failed attempt of anna already: four more wrong passwords
// reach its limit of five only then, and anna's next sign-in is refused with 429.
func countedAsFailure(a *support.App) bool {
	for range 4 {
		a.Login("anna", "falsch-geheim-2026", "")
	}
	return a.Login("anna", tokentest.Anna.Secret, "").Code == http.StatusTooManyRequests
}

// userID is the ID of the user with the name, "" if there is none.
func userID(a *support.App, name string) string {
	var id string
	_ = a.Pool.QueryRow(context.Background(), "SELECT id::text FROM users WHERE name = $1", name).Scan(&id)
	return id
}

// passwordHash is the stored hash of the user.
func passwordHash(t *testing.T, a *support.App, id string) string {
	t.Helper()
	var hash string
	if err := a.Pool.QueryRow(context.Background(), "SELECT password_hash FROM users WHERE id = $1", id).Scan(&hash); err != nil {
		t.Fatal(err)
	}
	return hash
}

// sessionCount counts the sessions of the user.
func sessionCount(t *testing.T, a *support.App, id string) int {
	t.Helper()
	var n int
	if err := a.Pool.QueryRow(context.Background(), "SELECT count(*) FROM sessions WHERE user_id = $1", id).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// sessionOpen tells whether the session is open.
func sessionOpen(t *testing.T, a *support.App, id string) bool {
	t.Helper()
	var open bool
	if err := a.Pool.QueryRow(context.Background(), "SELECT ended_at IS NULL FROM sessions WHERE id = $1", id).Scan(&open); err != nil {
		t.Fatal(err)
	}
	return open
}

// refuseNewUsersAtCommit installs a deferred constraint trigger that refuses every new user at the end of its
// transaction (after the hook ran).
func refuseNewUsersAtCommit(t *testing.T, a *support.App) {
	t.Helper()
	if _, err := a.Pool.Exec(context.Background(), `
		CREATE FUNCTION refuse_new_user() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN RAISE EXCEPTION 'new users refused (test fixture)'; END $$;
		CREATE CONSTRAINT TRIGGER refuse_new_user AFTER INSERT ON users
			DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION refuse_new_user();`); err != nil {
		t.Fatalf("given: trigger: %v", err)
	}
}

// discard is a logger that drops every line.
func discard() *slog.Logger { return slog.New(slog.DiscardHandler) }
