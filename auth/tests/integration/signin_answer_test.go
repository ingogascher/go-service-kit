package integration

import (
	"context"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/ingogascher/go-service-kit/auth/internal/shared/users"
	"github.com/ingogascher/go-service-kit/auth/tests/support"
	"github.com/ingogascher/go-service-kit/tokencheck/tokentest"
)

// signedInFields are the fields of the answer to a login or renewal, sorted.
var signedInFields = []string{"access_token", "expires_in", "must_change_password", "name", "role", "user_id"}

// endAnnasSession ends the open session of anna.
func endAnnasSession(t *testing.T, a *support.App) {
	t.Helper()
	if err := users.NewSessionRepository(a.DB.DB).End(context.Background(), tokentest.AnnaSession, tokentest.Anna.ID); err != nil {
		t.Fatalf("given: %v", err)
	}
}

// 056 TC-003 (ersetzt 052 TC-003) — the auth service answers with the token instead of a cookie; it sets and clears
// none (S-005, S-006).
func TestTC056_003_TokenInTheAnswerNeverACookie(t *testing.T) {
	expired := func() string {
		return support.Token(tokentest.Anna, tokentest.AnnaSession, -tokentest.TokenTTL-time.Minute)
	}
	login := func(secret string) func(a *support.App) *httptest.ResponseRecorder {
		return func(a *support.App) *httptest.ResponseRecorder { return a.Login("anna", secret, "") }
	}
	refresh := func(a *support.App) *httptest.ResponseRecorder { return a.Refresh(support.StandardToken()) }
	logout := func(token func() string) func(a *support.App) *httptest.ResponseRecorder {
		return func(a *support.App) *httptest.ResponseRecorder {
			return a.Do(http.MethodPost, "/auth/logout", nil, token(), "")
		}
	}
	cases := []struct {
		name       string
		state      func(t *testing.T, a *support.App) // nil: anna's session is open
		act        func(a *support.App) *httptest.ResponseRecorder
		wantStatus int
		wantEnded  bool
	}{
		{"login, right password", nil, login(tokentest.Anna.Secret), http.StatusOK, false},
		{"login, wrong password", nil, login("falsch-falsch-falsch"), http.StatusUnauthorized, false},
		{"refresh, valid token", nil, refresh, http.StatusOK, false},
		{"refresh, session ended", endAnnasSession, refresh, http.StatusUnauthorized, false},
		{"refresh, database unreachable", func(_ *testing.T, a *support.App) { a.Close() }, refresh, http.StatusServiceUnavailable, false},
		{"logout, token expired", nil, logout(expired), http.StatusNoContent, true},
		{"logout, no token", nil, logout(func() string { return "" }), http.StatusNoContent, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: standard users; anna's session in the state of the case
			a := support.Start(t)
			if tc.state != nil {
				tc.state(t, a)
			}

			// when: the route is called directly, the token as bearer token
			w := tc.act(a)

			// then
			if w.Code != tc.wantStatus {
				t.Fatalf("status %d, want %d", w.Code, tc.wantStatus)
			}
			if c := w.Header().Values("Set-Cookie"); len(c) != 0 {
				t.Errorf("Set-Cookie of %d cookies, want none", len(c))
			}
			checkNoSecrets(t, a.Logs.String(), []*httptest.ResponseRecorder{w}, []string{tokentest.Anna.Secret, "falsch-falsch-falsch"})
			if tc.wantStatus == http.StatusOK {
				checkSignedIn(t, support.Body(t, w))
			} else if support.IssuedToken(w) != "" {
				t.Error("token in the answer, want none")
			}
			if tc.wantEnded && a.Refresh(support.StandardToken()).Code != http.StatusUnauthorized {
				t.Error("the session still renews, want it ended")
			}
		})
	}
}

// checkSignedIn: the body names anna, her token and the remaining lifetime of that token, nothing else.
func checkSignedIn(t *testing.T, body map[string]any) {
	t.Helper()
	if fields := slices.Sorted(maps.Keys(body)); !slices.Equal(fields, signedInFields) {
		t.Fatalf("fields %v, want exactly %v", fields, signedInFields)
	}
	if body["user_id"] != tokentest.Anna.ID || body["name"] != "anna" || body["role"] != "user" {
		t.Errorf("user %v %v %v, want anna", body["user_id"], body["name"], body["role"])
	}
	token, _ := body["access_token"].(string)
	claims := support.Claims(t, token)
	exp, _ := claims["exp"].(float64)
	expiresIn, _ := body["expires_in"].(float64)
	if left := time.Until(time.Unix(int64(exp), 0)).Seconds(); claims["sub"] != tokentest.Anna.ID || expiresIn < left-5 || expiresIn > left+5 {
		t.Errorf("token of %v, expires_in %v, want anna's with about %.0f s", claims["sub"], body["expires_in"], left)
	}
}
