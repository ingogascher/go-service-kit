package integration

import (
	"context"
	"net/http"
	"slices"
	"testing"

	"github.com/ingogascher/go-service-kit/auth"
	"github.com/ingogascher/go-service-kit/auth/internal/shared/users"
	"github.com/ingogascher/go-service-kit/auth/tests/support"
	"github.com/ingogascher/go-service-kit/tokencheck"
	"github.com/ingogascher/go-service-kit/tokencheck/tokentest"
)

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
			token := support.Token(second, tokentest.AnnaSession, 0)
			if w := a.Do(http.MethodPost, account+tc.withdraw, tc.with, first, ""); w.Code != http.StatusOK {
				t.Fatalf("withdraw: status %d", w.Code)
			}
			before := usersSnapshot(t, a)

			// when
			w := a.Do(http.MethodPost, tc.path, tc.body, token, "")

			// then
			if w.Code != tc.wantStatus {
				t.Errorf("status %d, want %d", w.Code, tc.wantStatus)
			}
			if usersSnapshot(t, a) != before {
				t.Error("the accounts have changed")
			}
		})
	}
}

// 002 TC-043 — an admin withdraws the right while the person signs in, after the password was verified: no session
// (S-022).
func TestTC002_043_WithdrawnWhileSigningIn(t *testing.T) {
	account := "/auth/users/" + tokentest.Gast.ID
	cases := []struct {
		name string
		path string
		body any
	}{
		{"password reset", account + "/password", map[string]string{"password": startSecret}},
		{"deactivated", account + "/deactivate", nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: the own claims are read after the password is verified; right then the admin withdraws the right
			var withdraw func()
			a := support.Start(t, support.WithOptions(func(o *auth.Options) {
				o.Claims = auth.Claims{Names: []string{"plan"}, Values: func(context.Context, auth.DB, string) (map[string]any, error) {
					withdraw()
					return map[string]any{"plan": "a"}, nil
				}}
			}))
			admin := adminToken(t, a)
			withdraw = func() {
				if w := a.Do(http.MethodPost, tc.path, tc.body, admin, ""); w.Code != http.StatusOK {
					t.Errorf("withdraw: status %d", w.Code)
				}
			}

			// when
			w := a.Login(tokentest.Gast.Name, tokentest.Gast.Secret, "")

			// then
			if w.Code != http.StatusUnauthorized || support.Body(t, w)["error"] != "invalid_credentials" {
				t.Errorf("answer %d, want 401 invalid_credentials", w.Code)
			}
			open := slices.DeleteFunc(sessionsOf(t, a, tokentest.Gast.ID), func(s users.Session) bool { return s.EndedAt != nil })
			if len(open) != 0 {
				t.Errorf("open sessions %d, want 0", len(open))
			}
		})
	}
}
