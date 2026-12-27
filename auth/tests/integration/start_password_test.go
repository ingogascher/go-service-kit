package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ingogascher/go-service-kit/auth"
	"github.com/ingogascher/go-service-kit/auth/internal/shared/db"
	"github.com/ingogascher/go-service-kit/auth/tests/support"
	"github.com/ingogascher/go-service-kit/gateway"
	"github.com/ingogascher/go-service-kit/tokencheck"
	"github.com/ingogascher/go-service-kit/tokencheck/tokentest"
)

const (
	firstAdmin  = "chefin"
	startSecret = "start-geheim-2026"
	ownSecret   = "selbst-gewaehlt-2026"
	mustChange  = "must_change_password"
)

// startWithFirstAdmin starts the service on the database with the settings of the first admin.
func startWithFirstAdmin(t *testing.T, pool *pgxpool.Pool) *support.App {
	t.Helper()
	return support.Start(t, append(firstAdminOptions(true, firstAdmin, startSecret), support.OnDatabase(pool))...)
}

// standardDatabase is a database with the standard users.
func standardDatabase(t *testing.T) *pgxpool.Pool {
	t.Helper()
	pool := support.ResetDatabase(t)
	support.SeedStandardUsers(t, pool)
	return pool
}

// resetGast lets the admin reset the password of gast to startSecret.
func resetGast(t *testing.T, a *support.App) {
	t.Helper()
	w := a.Do(http.MethodPost, "/auth/users/"+tokentest.Gast.ID+"/password", map[string]string{"password": startSecret}, adminToken(t, a), "")
	if w.Code != http.StatusOK {
		t.Fatalf("reset: status %d", w.Code)
	}
}

// startPasswordCase is a case of TestTC002_027: the database, what happens on it, and the answer that tells whether
// the account in question has to change its password.
type startPasswordCase struct {
	name      string
	database  func(t *testing.T) *pgxpool.Pool
	happens   func(t *testing.T, pool *pgxpool.Pool) *support.App
	signIn    func(a *support.App) *httptest.ResponseRecorder
	wantMust  bool
	wantUsers int
}

func startPasswordCases() []startPasswordCase {
	login := func(name, secret string) func(a *support.App) *httptest.ResponseRecorder {
		return func(a *support.App) *httptest.ResponseRecorder { return a.Login(name, secret, "") }
	}
	return []startPasswordCase{
		{"no accounts, first start", support.ResetDatabase, startWithFirstAdmin, login(firstAdmin, startSecret), true, 1},
		{"accounts there, start", standardDatabase, startWithFirstAdmin, login(tokentest.Admin.Name, tokentest.Admin.Secret), false, 4},
		{"admin creates an account", standardDatabase, func(t *testing.T, pool *pgxpool.Pool) *support.App {
			a := startWithFirstAdmin(t, pool)
			body := map[string]string{"name": "clara", "role": "user", "password": startSecret}
			if w := a.Do(http.MethodPost, "/auth/users", body, adminToken(t, a), ""); w.Code != http.StatusCreated {
				t.Fatalf("create: status %d", w.Code)
			}
			return a
		}, login("clara", startSecret), true, 5},
		{"admin resets a password", standardDatabase, func(t *testing.T, pool *pgxpool.Pool) *support.App {
			a := startWithFirstAdmin(t, pool)
			resetGast(t, a)
			return a
		}, login(tokentest.Gast.Name, startSecret), true, 4},
		{"the person has changed it", standardDatabase, func(t *testing.T, pool *pgxpool.Pool) *support.App {
			a := startWithFirstAdmin(t, pool)
			resetGast(t, a)
			token := support.IssuedToken(a.Login(tokentest.Gast.Name, startSecret, ""))
			if w := changePassword(a, token, startSecret, ownSecret); w.Code != http.StatusOK {
				t.Fatalf("change: status %d", w.Code)
			}
			return a
		}, login(tokentest.Gast.Name, ownSecret), false, 4},
		{"account from before the flag", oldDatabase, func(t *testing.T, pool *pgxpool.Pool) *support.App {
			if err := db.Run(context.Background(), pool, db.Module()); err != nil {
				t.Fatalf("migration step: %v", err)
			}
			return startWithFirstAdmin(t, pool)
		}, func(a *support.App) *httptest.ResponseRecorder { return a.Refresh(support.StandardToken()) }, false, 4},
		{"test user", support.ResetDatabase, func(t *testing.T, pool *pgxpool.Pool) *support.App {
			env, _, _ := support.Prepare(t, support.OnDatabase(pool), support.WithEnv(environmentName, "test"))
			if err := seed(auth.SeedTestUsers, env); err != nil {
				t.Errorf("test users: %v", err)
			}
			return startWithFirstAdmin(t, pool)
		}, login(dora.Name, testUsers().Password), false, 3},
	}
}

// changePassword sends the change of the own password.
func changePassword(a *support.App, token, current, next string) *httptest.ResponseRecorder {
	return a.Do(http.MethodPost, "/auth/password", map[string]string{"current_password": current, "new_password": next}, token, "")
}

// checkMustChange: the answer is 200 and names the flag with the value.
func checkMustChange(t *testing.T, w *httptest.ResponseRecorder, want bool) {
	t.Helper()
	if w.Code != http.StatusOK {
		t.Errorf("status %d, want 200", w.Code)
		return
	}
	if got := support.Body(t, w)[mustChange]; got != want {
		t.Errorf("%s = %v, want %t", mustChange, got, want)
	}
}

// 002 TC-027 — a password the person did not choose has to be changed (S-021, S-022).
func TestTC002_027_WhoHasAStartPassword(t *testing.T) {
	for _, tc := range startPasswordCases() {
		t.Run(tc.name, func(t *testing.T) {
			// given: the database of the case
			pool := tc.database(t)

			// when: what the case names happens
			a := tc.happens(t, pool)

			// then
			if n := userCount(t, a); n != tc.wantUsers {
				t.Errorf("%d accounts, want %d", n, tc.wantUsers)
			}
			checkMustChange(t, tc.signIn(a), tc.wantMust)
		})
	}
}

// 002 TC-029 — the person changes the start password (S-025).
func TestTC002_029_ChangeTheStartPassword(t *testing.T) {
	cases := []struct {
		name          string
		current, next string
		wantStatus    int
		wantError     map[string]any // nil: changed
	}{
		{"valid", startSecret, ownSecret, http.StatusOK, nil},
		{"same as the current one", startSecret, startSecret, http.StatusUnprocessableEntity,
			map[string]any{"error": "invalid_user", "reason": "equals_current"}},
		{"wrong current one", "falsch-falsch-falsch", ownSecret, http.StatusUnauthorized, map[string]any{"error": "invalid_credentials"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: the first admin, signed in with the start password
			a := startWithFirstAdmin(t, support.ResetDatabase(t))
			token := support.IssuedToken(a.Login(firstAdmin, startSecret, ""))

			// when
			w := changePassword(a, token, tc.current, tc.next)

			// then
			if tc.wantError == nil {
				checkMustChange(t, w, false)
				checkMustChange(t, a.Refresh(token), false)
				checkMustChange(t, a.Login(firstAdmin, ownSecret, ""), false)
				return
			}
			body := support.Body(t, w)
			if w.Code != tc.wantStatus || body["error"] != tc.wantError["error"] || body["reason"] != tc.wantError["reason"] {
				t.Errorf("answer %d %v, want %d %v", w.Code, body, tc.wantStatus, tc.wantError)
			}
			checkMustChange(t, a.Refresh(token), true)
			checkMustChange(t, a.Login(firstAdmin, startSecret, ""), true)
		})
	}
}

// 002 TC-029 — an admin resets the password while the person changes it: the password of the admin wins (S-025, S-022).
func TestTC002_029_ResetWhileChanging(t *testing.T) {
	// given: gast with a start password; the admin resets it once the current one is verified, before the new one is stored
	const secondStart = "zweiter-start-2026"
	var reset func()
	a := support.Start(t, support.WithOptions(func(o *auth.Options) {
		o.PasswordRule = func(_, password string) string {
			if password == ownSecret {
				reset()
			}
			return ""
		}
	}))
	resetGast(t, a)
	admin := support.Token(tokentest.Admin, tokentest.AdminSession, 0)
	token := support.IssuedToken(a.Login(tokentest.Gast.Name, startSecret, ""))
	reset = func() {
		if w := a.Do(http.MethodPost, "/auth/users/"+tokentest.Gast.ID+"/password", map[string]string{"password": secondStart}, admin, ""); w.Code != http.StatusOK {
			t.Errorf("reset: status %d", w.Code)
		}
	}

	// when
	w := changePassword(a, token, startSecret, ownSecret)

	// then
	if w.Code != http.StatusUnauthorized || support.Body(t, w)["error"] != "invalid_credentials" {
		t.Errorf("answer %d %s, want 401 invalid_credentials", w.Code, w.Body)
	}
	if got := a.Login(tokentest.Gast.Name, ownSecret, "").Code; got != http.StatusUnauthorized {
		t.Errorf("sign-in with the overtaken password: status %d", got)
	}
	checkMustChange(t, a.Login(tokentest.Gast.Name, secondStart, ""), true)
}

// entrance is a browser at the gateway in front of the auth service and another service; it keeps the token cookie.
type entrance struct {
	t       *testing.T
	gateway http.Handler
	token   string
	mu      sync.Mutex
	reached []string // method and path of every request a service got
}

const (
	projectAddress = "http://localhost:8080"
	otherService   = "service-a"
)

// openEntrance puts the gateway in front of the auth service.
func openEntrance(t *testing.T, a *support.App) *entrance {
	t.Helper()
	e := &entrance{t: t}
	upstream := func(h http.Handler) *url.URL {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			e.mu.Lock()
			e.reached = append(e.reached, r.Method+" "+r.URL.Path)
			e.mu.Unlock()
			h.ServeHTTP(w, r)
		}))
		t.Cleanup(server.Close)
		u, err := url.Parse(server.URL)
		if err != nil {
			t.Fatalf("given: %v", err)
		}
		return u
	}
	project, _ := url.Parse(projectAddress)
	cfg := gateway.Config{ProjectURL: project, Issuer: tokentest.Issuer, IdleTimeout: time.Hour, MaxBodyBytes: 1 << 20, Upstreams: map[string]*url.URL{
		gateway.UpstreamAuth: upstream(a.Handler),
		otherService:         upstream(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })),
	}}
	admin := []tokencheck.Role{tokencheck.RoleAdmin}
	g, err := gateway.New(cfg, []gateway.Route{
		{Method: http.MethodPost, Path: "/auth/login", Upstream: gateway.UpstreamAuth, Public: true},
		{Method: http.MethodPost, Path: "/auth/refresh", Upstream: gateway.UpstreamAuth, Public: true},
		{Method: http.MethodPost, Path: "/auth/logout", Upstream: gateway.UpstreamAuth, Public: true},
		{Method: http.MethodGet, Path: "/auth/me", Upstream: gateway.UpstreamAuth},
		{Method: http.MethodPost, Path: "/auth/password", Upstream: gateway.UpstreamAuth},
		{Method: http.MethodGet, Path: "/auth/users", Upstream: gateway.UpstreamAuth, Roles: admin},
		{Method: http.MethodGet, Path: "/service-a/", Upstream: otherService},
		{Method: http.MethodGet, Path: "/admin/ui/", Upstream: otherService, Roles: admin, StripPrefix: true, WithoutToken: true},
	}, discard())
	if err != nil {
		t.Fatalf("given: gateway: %v", err)
	}
	if err := g.LoadKeys(t.Context()); err != nil {
		t.Fatalf("given: keys: %v", err)
	}
	e.gateway = g.Handler()
	return e
}

// call sends a request like the browser and keeps the cookie of the answer.
func (e *entrance) call(method, path string, body map[string]string) *httptest.ResponseRecorder {
	var content io.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		content = bytes.NewReader(raw)
	}
	r := httptest.NewRequest(method, path, content)
	r.Header.Set("Origin", projectAddress)
	if body != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	if e.token != "" {
		r.AddCookie(&http.Cookie{Name: gateway.CookieName, Value: e.token}) //nolint:gosec // G124: a request cookie carries no attributes
	}
	w := httptest.NewRecorder()
	e.gateway.ServeHTTP(w, r)
	for _, c := range w.Result().Cookies() {
		if c.Name == gateway.CookieName {
			e.token = c.Value
		}
	}
	return w
}

// forget empties what reached the services.
func (e *entrance) forget() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.reached = nil
}

// checkLocked: 403 password_change_required, and no service got the request (a renewal at the auth service aside).
func (e *entrance) checkLocked(w *httptest.ResponseRecorder) {
	e.t.Helper()
	if w.Code != http.StatusForbidden || strings.TrimSpace(w.Body.String()) != `{"error":"password_change_required"}` {
		e.t.Errorf("answer %d %s, want 403 password_change_required", w.Code, w.Body)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if i := slices.IndexFunc(e.reached, func(r string) bool { return r != "POST /auth/refresh" }); i >= 0 {
		e.t.Errorf("%s reached its service", e.reached[i])
	}
}

// expireFromBefore replaces the token by one that has expired and does not know the flag, as issued before the update.
func (e *entrance) expireFromBefore() {
	claims := tokentest.Claims(support.Claims(e.t, e.token)).Without(mustChange)
	e.token = tokentest.Sign(tokentest.K1, claims.IssuedAt(time.Now().Add(-tokentest.TokenTTL-time.Minute)))
}

// changeAndRenew changes the start password and renews the sign-in.
func (e *entrance) changeAndRenew() {
	e.call(http.MethodPost, "/auth/password", map[string]string{"current_password": startSecret, "new_password": ownSecret})
	e.call(http.MethodPost, "/auth/refresh", nil)
}

// 002 TC-028 — until the start password is changed the gateway refuses everything else (S-024).
func TestTC002_028_LockedUntilChanged(t *testing.T) {
	cases := []struct {
		name         string
		before       func(e *entrance) // nil: just signed in
		method, path string
		body         map[string]string
		wantStatus   int // 0: refused
		staysLocked  bool
	}{
		{name: "who am I", method: http.MethodGet, path: "/auth/me", wantStatus: http.StatusOK},
		{name: "change the password", method: http.MethodPost, path: "/auth/password",
			body: map[string]string{"current_password": startSecret, "new_password": ownSecret}, wantStatus: http.StatusOK},
		{name: "sign out", method: http.MethodPost, path: "/auth/logout", wantStatus: http.StatusNoContent},
		{name: "renew the sign-in", method: http.MethodPost, path: "/auth/refresh", wantStatus: http.StatusOK, staysLocked: true},
		{name: "list the accounts", method: http.MethodGet, path: "/auth/users"},
		{name: "list the accounts, token renewed by the gateway", before: (*entrance).expireFromBefore, method: http.MethodGet, path: "/auth/users"},
		{name: "route of another service", method: http.MethodGet, path: "/service-a/x"},
		{name: "foreign web interface", method: http.MethodGet, path: "/admin/ui/"},
		{name: "list the accounts after change and renewal", before: (*entrance).changeAndRenew, method: http.MethodGet, path: "/auth/users", wantStatus: http.StatusOK},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: the first admin, signed in at the gateway with the start password
			e := openEntrance(t, startWithFirstAdmin(t, support.ResetDatabase(t)))
			e.call(http.MethodPost, "/auth/login", map[string]string{"name": firstAdmin, "password": startSecret})
			if tc.before != nil {
				tc.before(e)
			}
			e.forget()

			// when
			w := e.call(tc.method, tc.path, tc.body)

			// then
			if tc.wantStatus == 0 {
				e.checkLocked(w)
				return
			}
			if w.Code != tc.wantStatus {
				t.Errorf("status %d, want %d", w.Code, tc.wantStatus)
			}
			if tc.staysLocked {
				e.forget()
				e.checkLocked(e.call(http.MethodGet, "/auth/users", nil))
			}
		})
	}
}
