package integration

import (
	"maps"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/ingogascher/go-service-kit/tokencheck/tokentest"

	"github.com/ingogascher/go-service-kit/auth/tests/support"
)

// invalidRequest is the exact answer body to a body the auth service cannot read.
var invalidRequest = map[string]any{"error": "invalid_request"}

// strictCase is a case of TestTC015_001: caller, request and the expected answer.
type strictCase struct {
	name       string
	caller     string // admin, anna; "" without token
	path       string
	body       map[string]any
	wantStatus int
	wantBody   map[string]any // nil: not checked
	unchanged  bool
	then       func(t *testing.T, a *support.App, annaTokens []string)
}

// strictCases are the examples of 015 TC-001.
func strictCases() []strictCase {
	anna, gast := tokentest.Anna.ID, tokentest.Gast.ID
	clara := map[string]any{"name": "clara", "role": "user", "password": claraSecret}
	return []strictCase{
		{"admin creates clara with active false", "admin", "/auth/users", with(clara, "active", false),
			http.StatusBadRequest, invalidRequest, true, nil},
		{"admin creates with Name instead of name", "admin", "/auth/users",
			map[string]any{"Name": "clara", "role": "user", "password": claraSecret}, http.StatusBadRequest, invalidRequest, true, nil},
		{"admin changes anna's role to guest with gast's user_id", "admin", "/auth/users/" + anna + "/role",
			map[string]any{"role": "guest", "user_id": gast}, http.StatusBadRequest, nil, true, nil},
		{"admin changes the role of an unknown user ID with x", "admin", "/auth/users/" + unknownID + "/role",
			map[string]any{"role": "guest", "x": 1}, http.StatusBadRequest, nil, false, nil},
		{"admin resets anna's password with role admin", "admin", "/auth/users/" + anna + "/password",
			map[string]any{"password": newSecret, "role": "admin"}, http.StatusBadRequest, nil, true, nil},
		{"anna creates with an extra field", "anna", "/auth/users", with(clara, "x", 1),
			http.StatusForbidden, nil, true, nil},
		{"without token, anna's role with an extra field", "", "/auth/users/" + anna + "/role",
			map[string]any{"role": "guest", "x": 1}, http.StatusUnauthorized, nil, true, nil},
		{"admin changes anna's role to guest with exactly the role", "admin", "/auth/users/" + anna + "/role",
			map[string]any{"role": "guest"}, http.StatusOK, nil, false, annaIsGuestAndKeepsHerSessions},
	}
}

// with is a copy of body with one more field.
func with(body map[string]any, key string, value any) map[string]any {
	out := maps.Clone(body)
	out[key] = value
	return out
}

// 015 TC-001 — a field the contract of the route does not name is refused with 400 invalid_request; nothing changes
// (S-001, S-002, S-005).
func TestTC015_001_UnknownFieldInTheBody(t *testing.T) {
	for _, tc := range strictCases() {
		t.Run(tc.name, func(t *testing.T) {
			// given: standard users; anna has two open sessions; the caller of the case
			a := support.Start(t)
			support.OpenSession(t, a.Pool, tokentest.Anna.ID, tokentest.AnnaSession2, time.Now().Add(-time.Hour))
			annaTokens := []string{support.StandardToken(), support.Token(tokentest.Anna, tokentest.AnnaSession2, 0)}
			token := ""
			if tc.caller != "" {
				token = callerToken(t, a, tc.caller, annaTokens)
			}
			before := usersSnapshot(t, a)

			// when
			w := a.Do(http.MethodPost, tc.path, tc.body, token, "")

			// then
			if w.Code != tc.wantStatus {
				t.Fatalf("status %d, want %d (body %s)", w.Code, tc.wantStatus, w.Body.String())
			}
			if tc.wantBody != nil && !maps.Equal(support.Body(t, w), tc.wantBody) {
				t.Errorf("body %s, want exactly %v", w.Body.String(), tc.wantBody)
			}
			if tc.unchanged {
				checkNothingChanged(t, a, before, annaTokens)
				if n := outboxCount(t, a); n != 0 {
					t.Errorf("%d user events in the outbox, want none", n)
				}
			}
			if tc.then != nil {
				tc.then(t, a, annaTokens)
			}
		})
	}
}

// 015 TC-002 — a login with an unknown field does not count as a failed attempt of the login brake (S-003).
func TestTC015_002_LoginWithUnknownFieldDoesNotCount(t *testing.T) {
	// given: standard users; five logins of anna from A with a wrong password and the extra field x
	a := support.Start(t)
	var refused []*httptest.ResponseRecorder
	for range 5 {
		refused = append(refused, a.Do(http.MethodPost, "/auth/login",
			map[string]any{"name": "anna", "password": "falsch-falsch-falsch", "x": 1}, "", ""))
	}

	// when: anna signs in from A with the right password and no extra field
	w := a.Login("anna", tokentest.Anna.Secret, "")

	// then
	for i, r := range refused {
		if r.Code != http.StatusBadRequest || !maps.Equal(support.Body(t, r), invalidRequest) || len(r.Header().Values("Set-Cookie")) != 0 {
			t.Errorf("login %d with extra field: %d %s (cookie %v), want 400 exactly %v without cookie",
				i+1, r.Code, r.Body.String(), len(r.Header().Values("Set-Cookie")) != 0, invalidRequest)
		}
	}
	if w.Code != http.StatusOK {
		t.Fatalf("login afterwards %d, want 200", w.Code)
	}
}
