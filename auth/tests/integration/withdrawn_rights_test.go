package integration

import (
	"context"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ingogascher/go-service-kit/auth/tests/support"
	"github.com/ingogascher/go-service-kit/tokencheck"
	"github.com/ingogascher/go-service-kit/tokencheck/tokentest"
)

const secondAdminSession = "5e6f7a8b-9c0d-4e1f-8a2b-3c4d5e6f7a8b"

// storedUsers is every account with what an admin can change of it.
func storedUsers(t *testing.T, a *support.App) []string {
	t.Helper()
	rows, err := a.Pool.Query(context.Background(), "SELECT name || ' ' || role || ' ' || active || ' ' || password_hash FROM users ORDER BY name")
	if err != nil {
		t.Fatal(err)
	}
	users, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	return users
}

// 002 TC-041 — what an admin takes away from another one is gone at once, although the token of that one is still
// valid (S-022, S-024).
func TestTC002_041_WithdrawnRightsAreGoneAtOnce(t *testing.T) {
	second := tokentest.Anna
	second.Role = string(tokencheck.RoleAdmin)
	account := "/auth/users/" + second.ID
	cases := []struct {
		name       string
		withdraw   string
		with       any
		path       string
		body       any
		wantStatus int
	}{
		{"deactivated, reactivates itself", "/deactivate", nil, account + "/reactivate", nil, http.StatusUnauthorized},
		{"no longer admin, takes the role back", "/role", map[string]string{"role": "user"},
			account + "/role", map[string]string{"role": "admin"}, http.StatusForbidden},
		{"password reset, creates an account", "/password", map[string]string{"password": startSecret},
			"/auth/users", map[string]string{"name": "clara", "role": "admin", "password": startSecret}, http.StatusUnauthorized},
		{"deactivated, changes its password", "/deactivate", nil,
			"/auth/password", map[string]string{"current_password": second.Secret, "new_password": ownSecret}, http.StatusUnauthorized},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: two admins signed in, the first withdraws the right of the second
			a := support.Start(t)
			first := adminToken(t, a)
			if w := a.Do(http.MethodPost, account+"/role", map[string]string{"role": "admin"}, first, ""); w.Code != http.StatusOK {
				t.Fatalf("second admin: status %d", w.Code)
			}
			support.OpenSession(t, a.Pool, second.ID, secondAdminSession, time.Now().Add(-time.Hour))
			token := support.Token(second, secondAdminSession, 0)
			if w := a.Do(http.MethodPost, account+tc.withdraw, tc.with, first, ""); w.Code != http.StatusOK {
				t.Fatalf("withdraw: status %d", w.Code)
			}
			before := storedUsers(t, a)

			// when
			w := a.Do(http.MethodPost, tc.path, tc.body, token, "")

			// then
			if w.Code != tc.wantStatus {
				t.Errorf("status %d, want %d", w.Code, tc.wantStatus)
			}
			if after := storedUsers(t, a); !slices.Equal(before, after) {
				t.Errorf("accounts %v, want unchanged %v", after, before)
			}
		})
	}
}
