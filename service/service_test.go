package service_test

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/ingogascher/go-service-kit/service/servicetest"
	"github.com/ingogascher/go-service-kit/tokencheck"
)

// roleEditor is a role of an own role set of a project.
const roleEditor tokencheck.Role = "editor"

// 023 TC-001 — the role set of the building block: none is admin, user, guest; an own set with its roles; a name that
// is no role name stops the start, the error names it (S-001).
func TestTC023_001_RoleSetOfTheStart(t *testing.T) {
	cases := []struct {
		name      string
		roles     []tokencheck.Role
		tokenRole tokencheck.Role
		wantNamed string // "": starts, the request gets 200
	}{
		{"no role set, token guest", nil, tokencheck.RoleGuest, ""},
		{"admin, user, editor, token editor", []tokencheck.Role{tokencheck.RoleAdmin, tokencheck.RoleUser, roleEditor}, roleEditor, ""},
		{"admin, Admin!", []tokencheck.Role{tokencheck.RoleAdmin, "Admin!"}, "", "Admin!"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: a valid environment with the stand-in auth service, a broker address nobody listens on
			env := servicetest.Standard(servicetest.AuthService(t).URL)
			token := servicetest.Token(tc.tokenRole, "auth-service")

			// when
			got := startAndAsk(t, env, tc.roles, routePath(tc.tokenRole), token)

			// then
			if tc.wantNamed != "" {
				if got.err == nil || !strings.Contains(got.err.Error(), tc.wantNamed) {
					t.Fatalf("start result %v; want no start, the error naming %q", got.err, tc.wantNamed)
				}
				return
			}
			if got.err != nil {
				t.Fatalf("start failed: %v; want started", got.err)
			}
			if got.status != http.StatusOK {
				t.Errorf("request with a %s token: %d, want 200", tc.tokenRole, got.status)
			}
		})
	}
}

// 023 TC-002 — the issuer from AUTH_TOKEN_ISSUER (default auth-service); a token of another issuer gets 401 (S-002).
func TestTC023_002_IssuerFromTheEnvironment(t *testing.T) {
	cases := []struct {
		name        string
		issuer      string // "": AUTH_TOKEN_ISSUER unset
		tokenIssuer string
		want        int
	}{
		{"unset, token of auth-service", "", "auth-service", http.StatusOK},
		{"mein-auth, token of mein-auth", "mein-auth", "mein-auth", http.StatusOK},
		{"mein-auth, token of auth-service", "mein-auth", "auth-service", http.StatusUnauthorized},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: a valid environment, AUTH_SERVICE_URL at the stand-in auth service that serves the keys
			env := servicetest.Standard(servicetest.AuthService(t).URL)
			if tc.issuer != "" {
				env = env.With("AUTH_TOKEN_ISSUER", tc.issuer)
			}
			token := servicetest.Token(tokencheck.RoleUser, tc.tokenIssuer)

			// when
			got := startAndAsk(t, env, nil, routePath(tokencheck.RoleUser), token)

			// then
			if got.err != nil {
				t.Fatalf("start failed: %v; want started", got.err)
			}
			if got.status != tc.want {
				t.Errorf("request with a token of %s: %d, want %d", tc.tokenIssuer, got.status, tc.want)
			}
		})
	}
}

// 023 TC-003 — a start without the keys of the auth service: the service runs, one log line service.keys_missing,
// a request with a valid token gets 503; an auth service that does not answer holds the start at most 11 s; with
// the keys no such log line (S-003, S-004).
func TestTC023_003_StartWithoutKeys(t *testing.T) {
	cases := []struct {
		name        string
		authURL     func(t *testing.T) string
		wantMissing int
		wantStatus  int // 0: not checked
	}{
		{"auth service refuses the connection", func(*testing.T) string { return servicetest.Refusing }, 1, http.StatusServiceUnavailable},
		{"auth service takes the connection, never answers", func(t *testing.T) string { return servicetest.SilentAuthService(t).URL }, 1, 0},
		{"auth service serves the keys", func(t *testing.T) string { return servicetest.AuthService(t).URL }, 0, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: a valid environment, a broker address nobody listens on, the auth service of the case
			env := servicetest.Standard(tc.authURL(t))
			token := servicetest.Token(tokencheck.RoleUser, "auth-service")

			// when
			got := startAndAsk(t, env, nil, routePath(tokencheck.RoleUser), token)

			// then
			if got.err != nil {
				t.Fatalf("start failed: %v; want started", got.err)
			}
			if got.took > 11*time.Second {
				t.Errorf("start took %v, want at most 11 s", got.took)
			}
			if got.health != http.StatusOK {
				t.Errorf("health: %d, want 200", got.health)
			}
			if n := got.keysMissingLines(); n != tc.wantMissing {
				t.Errorf("%d log lines %s, want %d:\n%s", n, keysMissing, tc.wantMissing, got.logs.String())
			}
			if tc.wantStatus != 0 && got.status != tc.wantStatus {
				t.Errorf("request with a valid token: %d, want %d", got.status, tc.wantStatus)
			}
		})
	}
}

// 023 TC-005 — a missing or invalid setting the service cannot start without stops the start; the error names it
// (S-005).
func TestTC023_005_MissingOrInvalidSettingStopsTheStart(t *testing.T) {
	cases := []struct {
		name   string
		change func(servicetest.Env) servicetest.Env
		named  string
	}{
		{"OTEL_SERVICE_NAME missing", func(e servicetest.Env) servicetest.Env { return e.Without("OTEL_SERVICE_NAME") }, "OTEL_SERVICE_NAME"},
		{"RABBITMQ_PASSWORD missing", func(e servicetest.Env) servicetest.Env { return e.Without("RABBITMQ_PASSWORD") }, "RABBITMQ_PASSWORD"},
		{"RABBITMQ_RETRY_INTERVAL=abc", func(e servicetest.Env) servicetest.Env { return e.With("RABBITMQ_RETRY_INTERVAL", "abc") }, "RABBITMQ_RETRY_INTERVAL"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: the valid environment, changed after the case
			env := tc.change(servicetest.Standard(servicetest.AuthService(t).URL))

			// when
			got := startAndAsk(t, env, nil, routePath(tokencheck.RoleUser), "")

			// then
			if got.err == nil || !strings.Contains(got.err.Error(), tc.named) {
				t.Fatalf("start result %v; want no start, the error naming %s", got.err, tc.named)
			}
		})
	}
}
