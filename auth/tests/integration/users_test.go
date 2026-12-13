package integration

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ingogascher/go-service-kit/tokencheck/tokentest"

	"github.com/ingogascher/go-service-kit/auth/internal/shared/users"
	"github.com/ingogascher/go-service-kit/auth/tests/support"
)

const (
	claraSecret = "clara-start-2026"
	newSecret   = "neu-gesetzt-2026"
	secondAdmin = "5d4c3b2a-1f0e-4d9c-8b7a-6f5e4d3c2b1a"
	unknownID   = "00000000-0000-4000-8000-000000000000"
	listSession = "6e5d4c3b-2a19-4f08-8e7d-6c5b4a392817"
)

// usersSnapshot is the content of the users table, password hashes included.
func usersSnapshot(t *testing.T, a *support.App) string {
	t.Helper()
	rows, err := a.Pool.Query(context.Background(), "SELECT id::text, name, role, active, password_hash FROM users ORDER BY id")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var b strings.Builder
	for rows.Next() {
		var id, name, role, hash string
		var active bool
		if err := rows.Scan(&id, &name, &role, &active, &hash); err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(&b, "%s %s %s %v %s\n", id, name, role, active, hash)
	}
	return b.String()
}

// checkNothingChanged: the users are as before, every active standard user signs in with the known password, and
// both of anna's sessions renew.
func checkNothingChanged(t *testing.T, a *support.App, before string, annaTokens []string) {
	t.Helper()
	if after := usersSnapshot(t, a); after != before {
		t.Fatalf("users changed:\nbefore\n%s\nafter\n%s", before, after)
	}
	for _, u := range tokentest.StandardUsers {
		if u.Active && a.Login(u.Name, u.Secret, "198.51.100.2").Code != http.StatusOK {
			t.Errorf("%s does not sign in any more", u.Name)
		}
	}
	for i, token := range annaTokens {
		if a.Refresh(token).Code != http.StatusOK {
			t.Errorf("refresh with anna's session %d failed", i+1)
		}
	}
}

func ok(code int) bool { return code >= 200 && code < 300 }

// userManagementCase is a case of TestUserManagement.
type userManagementCase struct {
	name       string
	caller     string // admin, anna, gast
	situation  string // "", "second admin", "second admin deactivated"
	method     string
	path       string
	body       any
	wantStatus int // 0: success (2xx)
	wantReason bool
	unchanged  bool
	then       func(t *testing.T, a *support.App, annaTokens []string)
}

// userManagementCases are the cases of TestUserManagement.
func userManagementCases() []userManagementCase {
	anna, gast, bernd, admin := tokentest.Anna.ID, tokentest.Gast.ID, tokentest.Bernd.ID, tokentest.Admin.ID
	return []userManagementCase{
		{"admin creates clara", "admin", "", http.MethodPost, "/auth/users", map[string]string{"name": "clara", "role": "user", "password": claraSecret}, 0, false, false,
			claraSignsIn},
		{"admin changes anna's role to guest", "admin", "", http.MethodPost, "/auth/users/" + anna + "/role", map[string]string{"role": "guest"}, 0, false, false,
			annaIsGuestAndKeepsHerSessions},
		{"admin deactivates anna", "admin", "", http.MethodPost, "/auth/users/" + anna + "/deactivate", nil, 0, false, false,
			annaIsLockedOut},
		{"admin reactivates bernd", "admin", "", http.MethodPost, "/auth/users/" + bernd + "/reactivate", nil, 0, false, false,
			berndSignsIn},
		{"admin resets anna's password", "admin", "", http.MethodPost, "/auth/users/" + anna + "/password", map[string]string{"password": newSecret}, 0, false, false,
			annaHasOnlyTheNewPassword},
		{"admin reads the user list", "admin", "", http.MethodGet, "/auth/users", nil, 0, false, false,
			listShowsTheStandardUsers},
		{"anna creates a user", "anna", "", http.MethodPost, "/auth/users", map[string]string{"name": "clara", "role": "user", "password": claraSecret}, http.StatusForbidden, false, true, nil},
		{"anna makes herself admin", "anna", "", http.MethodPost, "/auth/users/" + anna + "/role", map[string]string{"role": "admin"}, http.StatusForbidden, false, true, nil},
		{"anna changes gast's role", "anna", "", http.MethodPost, "/auth/users/" + gast + "/role", map[string]string{"role": "user"}, http.StatusForbidden, false, true, nil},
		{"anna deactivates gast", "anna", "", http.MethodPost, "/auth/users/" + gast + "/deactivate", nil, http.StatusForbidden, false, true, nil},
		{"anna reactivates bernd", "anna", "", http.MethodPost, "/auth/users/" + bernd + "/reactivate", nil, http.StatusForbidden, false, true, nil},
		{"anna resets gast's password", "anna", "", http.MethodPost, "/auth/users/" + gast + "/password", map[string]string{"password": newSecret}, http.StatusForbidden, false, true, nil},
		{"anna resets her own password", "anna", "", http.MethodPost, "/auth/users/" + anna + "/password", map[string]string{"password": newSecret}, http.StatusForbidden, false, true, nil},
		{"anna reads the user list", "anna", "", http.MethodGet, "/auth/users", nil, http.StatusForbidden, false, false, nil},
		{"gast reads the user list", "gast", "", http.MethodGet, "/auth/users", nil, http.StatusForbidden, false, false, nil},
		{"only active admin deactivates himself", "admin", "", http.MethodPost, "/auth/users/" + admin + "/deactivate", nil, http.StatusConflict, false, true, nil},
		{"only active admin makes himself user", "admin", "", http.MethodPost, "/auth/users/" + admin + "/role", map[string]string{"role": "user"}, http.StatusConflict, false, true, nil},
		{"admin deactivates the second active admin", "admin", "second admin", http.MethodPost, "/auth/users/" + secondAdmin + "/deactivate", nil, 0, false, false, nil},
		{"second admin deactivated, admin deactivates himself", "admin", "second admin deactivated", http.MethodPost, "/auth/users/" + admin + "/deactivate", nil, http.StatusConflict, false, true, nil},
		{"admin creates clara with 11 characters", "admin", "", http.MethodPost, "/auth/users", map[string]string{"name": "clara", "role": "user", "password": "kurz-11-zei"}, http.StatusUnprocessableEntity, true, true, nil},
		{"admin resets anna's password to 129 characters", "admin", "", http.MethodPost, "/auth/users/" + anna + "/password", map[string]string{"password": strings.Repeat("a", 129)}, http.StatusUnprocessableEntity, true, true, nil},
		{"admin creates Anna", "admin", "", http.MethodPost, "/auth/users", map[string]string{"name": "Anna", "role": "user", "password": claraSecret}, http.StatusConflict, false, true, nil},
		{"admin creates clara as superuser", "admin", "", http.MethodPost, "/auth/users", map[string]string{"name": "clara", "role": "superuser", "password": claraSecret}, http.StatusUnprocessableEntity, true, true, nil},
		{"admin deactivates an unknown user ID", "admin", "", http.MethodPost, "/auth/users/" + unknownID + "/deactivate", nil, http.StatusNotFound, false, false, nil},
		// TC-017 — guard: the own user and the own password are open to guest (S-025).
		{"gast reads its own user", "gast", "", http.MethodGet, "/auth/me", nil, 0, false, false, nil},
		{"gast changes its own password", "gast", "", http.MethodPost, "/auth/password",
			map[string]string{"current_password": tokentest.Gast.Secret, "new_password": "gast-neu-geheim-2027"}, 0, false, false, nil},
	}
}

// User management: only admins, never the last active admin, rules for passwords, names and roles.
func TestUserManagement(t *testing.T) {
	for _, tc := range userManagementCases() {
		t.Run(tc.name, func(t *testing.T) {
			// given: standard users; anna has two open sessions; the situation of the case
			a := support.Start(t)
			support.OpenSession(t, a.Pool, tokentest.Anna.ID, tokentest.AnnaSession2, time.Now().Add(-time.Hour))
			annaTokens := []string{support.StandardToken(), support.Token(tokentest.Anna, tokentest.AnnaSession2, 0)}
			if tc.situation != "" {
				addSecondAdmin(t, a, tc.situation == "second admin")
			}
			token := callerToken(t, a, tc.caller, annaTokens)
			before := usersSnapshot(t, a)

			// when
			w := a.Do(tc.method, tc.path, tc.body, token, "")

			// then
			if tc.wantStatus == 0 && !ok(w.Code) || tc.wantStatus != 0 && w.Code != tc.wantStatus {
				t.Fatalf("status %d, want %d (0 = success)", w.Code, tc.wantStatus)
			}
			if tc.wantReason {
				if reason, _ := support.Body(t, w)["reason"].(string); reason == "" {
					t.Errorf("no reason in %q", w.Body.String())
				}
			}
			if tc.unchanged {
				checkNothingChanged(t, a, before, annaTokens)
			}
			if tc.then != nil {
				tc.then(t, a, annaTokens)
			}
		})
	}
}

// addSecondAdmin inserts a second admin, active or deactivated.
func addSecondAdmin(t *testing.T, a *support.App, active bool) {
	t.Helper()
	if _, err := a.Pool.Exec(context.Background(),
		"INSERT INTO users (id, name, role, active, password_hash) SELECT $1, 'zweitadmin', 'admin', $2, password_hash FROM users WHERE id = $3",
		secondAdmin, active, tokentest.Admin.ID); err != nil {
		t.Fatal(err)
	}
}

// listUsers reads the user list as admin, by user ID.
func listUsers(t *testing.T, a *support.App) map[string]map[string]any {
	t.Helper()
	support.OpenSession(t, a.Pool, tokentest.Admin.ID, listSession, time.Now())
	w := a.Do(http.MethodGet, "/auth/users", nil, support.Token(tokentest.Admin, listSession, 0), "")
	if w.Code != http.StatusOK {
		t.Fatalf("user list %d", w.Code)
	}
	list, _ := support.Body(t, w)["users"].([]any)
	out := map[string]map[string]any{}
	for _, entry := range list {
		u, _ := entry.(map[string]any)
		id, _ := u["user_id"].(string)
		out[id] = u
	}
	return out
}

func listedRole(t *testing.T, a *support.App, id string) any {
	t.Helper()
	return listUsers(t, a)[id]["role"]
}

// Passwords are only stored as Argon2id hash.
func TestPasswordsOnlyAsArgon2idHash(t *testing.T) {
	// given: standard users; a unique password P
	a := support.Start(t)
	p := fmt.Sprintf("eindeutig-%d-passwort", time.Now().UnixNano())

	// when
	w := a.Do(http.MethodPost, "/auth/users", map[string]string{"name": "clara", "role": "user", "password": p}, adminToken(t, a), "")

	// then
	if !ok(w.Code) {
		t.Fatalf("create clara %d", w.Code)
	}
	dump := databaseDump(t, a)
	if strings.Contains(dump, p) {
		t.Fatal("the database contains the password")
	}
	var hash string
	if err := a.Pool.QueryRow(context.Background(), "SELECT password_hash FROM users WHERE name = 'clara'").Scan(&hash); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(hash, "$argon2id$") {
		t.Fatalf("stored value %q is not an Argon2id PHC string", hash[:min(len(hash), 12)])
	}
}

// databaseDump is every row of every table of the service's database as text.
func databaseDump(t *testing.T, a *support.App) string {
	t.Helper()
	ctx := context.Background()
	rows, err := a.Pool.Query(ctx, "SELECT quote_ident(table_schema) || '.' || quote_ident(table_name) FROM information_schema.tables WHERE table_schema NOT IN ('pg_catalog', 'information_schema')")
	if err != nil {
		t.Fatal(err)
	}
	var tables []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		tables = append(tables, name)
	}
	rows.Close()
	var b strings.Builder
	for _, table := range tables {
		var content string
		if err := a.Pool.QueryRow(ctx, "SELECT coalesce(string_agg(t::text, E'\\n'), '') FROM "+table+" t").Scan(&content); err != nil {
			t.Fatal(err)
		}
		b.WriteString(content)
	}
	if len(tables) == 0 {
		t.Fatal("no tables found")
	}
	return b.String()
}

// callerToken is the token of the caller: admin, anna (her first session) or gast (with an open session).
func callerToken(t *testing.T, a *support.App, caller string, annaTokens []string) string {
	t.Helper()
	switch caller {
	case "admin":
		return adminToken(t, a)
	case "gast":
		support.OpenSession(t, a.Pool, tokentest.Gast.ID, tokentest.GastSession, time.Now().Add(-time.Hour))
		return support.Token(tokentest.Gast, tokentest.GastSession, 0)
	}
	return annaTokens[0]
}

// claraSignsIn: clara signs in with her start password.
func claraSignsIn(t *testing.T, a *support.App, _ []string) {
	if a.Login("clara", claraSecret, "").Code != http.StatusOK {
		t.Error("clara does not sign in")
	}
}

// annaIsGuestAndKeepsHerSessions: the list shows anna as guest; both of her sessions still renew.
func annaIsGuestAndKeepsHerSessions(t *testing.T, a *support.App, annaTokens []string) {
	if role := listedRole(t, a, tokentest.Anna.ID); role != "guest" {
		t.Errorf("list shows anna with %q", role)
	}
	for _, token := range annaTokens {
		if a.Refresh(token).Code != http.StatusOK {
			t.Error("anna's session ended")
		}
	}
}

// annaIsLockedOut: anna no longer signs in; none of her sessions renews.
func annaIsLockedOut(t *testing.T, a *support.App, annaTokens []string) {
	if a.Login("anna", tokentest.Anna.Secret, "").Code != http.StatusUnauthorized {
		t.Error("anna still signs in")
	}
	for _, token := range annaTokens {
		if a.Refresh(token).Code != http.StatusUnauthorized {
			t.Error("anna's session still renews")
		}
	}
}

// berndSignsIn: bernd signs in again.
func berndSignsIn(t *testing.T, a *support.App, _ []string) {
	if a.Login("bernd", tokentest.Bernd.Secret, "").Code != http.StatusOK {
		t.Error("bernd does not sign in")
	}
}

// annaHasOnlyTheNewPassword: anna signs in only with the new password; none of her sessions renews.
func annaHasOnlyTheNewPassword(t *testing.T, a *support.App, annaTokens []string) {
	if a.Login("anna", newSecret, "").Code != http.StatusOK {
		t.Error("login with the new password failed")
	}
	if a.Login("anna", tokentest.Anna.Secret, "").Code != http.StatusUnauthorized {
		t.Error("login with the old password did not fail")
	}
	for _, token := range annaTokens {
		if a.Refresh(token).Code != http.StatusUnauthorized {
			t.Error("anna's session still renews")
		}
	}
}

// listShowsTheStandardUsers: the list shows exactly the standard users with name, role and state.
func listShowsTheStandardUsers(t *testing.T, a *support.App, _ []string) {
	users := listUsers(t, a)
	if len(users) != 4 {
		t.Fatalf("%d users listed, want 4", len(users))
	}
	for _, u := range tokentest.StandardUsers {
		got, found := users[u.ID]
		if !found || got["name"] != u.Name || got["role"] != u.Role || got["active"] != u.Active {
			t.Errorf("listed %v, want %s %s active=%v", got, u.Name, u.Role, u.Active)
		}
	}
}

// An admin creates users only with a name after the rule for user names.
func TestCreateUserNameRule(t *testing.T) {
	cases := []struct {
		name, user string
		wantStatus int
		wantReason string
	}{
		{"name with a space", "qa anna", http.StatusUnprocessableEntity, "invalid_name"},
		{"mail address", "anna.mueller@example.org", http.StatusCreated, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: standard users; admin signed in
			a := support.Start(t)
			token := adminToken(t, a)

			// when
			w := a.Do(http.MethodPost, "/auth/users", map[string]string{"name": tc.user, "role": "user", "password": claraSecret}, token, "")

			// then
			if w.Code != tc.wantStatus {
				t.Fatalf("status %d %q, want %d", w.Code, w.Body.String(), tc.wantStatus)
			}
			if tc.wantReason == "" {
				return
			}
			if reason := support.Body(t, w)["reason"]; reason != tc.wantReason {
				t.Errorf("reason %v, want %s", reason, tc.wantReason)
			}
			if n := userCount(t, a); n != len(tokentest.StandardUsers) {
				t.Errorf("%d users, want %d (none added)", n, len(tokentest.StandardUsers))
			}
		})
	}
}

// The search for the active admins reads users through an index, not by a full scan.
func TestActiveAdminsQueryUsesAnIndex(t *testing.T) {
	// given: the database after all migrations with 10,000 users and 3 active admins; statistics updated
	ctx := context.Background()
	pool := support.ResetDatabase(t)
	for _, seed := range []string{
		"INSERT INTO users (name, role, password_hash) SELECT 'nutzer' || g, 'user', 'x' FROM generate_series(1, 10000) g",
		"INSERT INTO users (name, role, password_hash) SELECT 'admin' || g, 'admin', 'x' FROM generate_series(1, 3) g",
		"ANALYZE users",
	} {
		if _, err := pool.Exec(ctx, seed); err != nil {
			t.Fatalf("given: %v", err)
		}
	}

	// when
	rows, err := pool.Query(ctx, "EXPLAIN "+users.ActiveAdminsQuery)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := pgx.CollectRows(rows, pgx.RowTo[string])

	// then
	if err != nil {
		t.Fatal(err)
	}
	text := strings.Join(plan, "\n")
	if strings.Contains(text, "Seq Scan on users") || !strings.Contains(text, "Index") {
		t.Fatalf("plan reads users without an index:\n%s", text)
	}
}
