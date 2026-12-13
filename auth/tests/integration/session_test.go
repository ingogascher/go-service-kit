package integration

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/ingogascher/go-service-kit/tokencheck/tokentest"

	"github.com/ingogascher/go-service-kit/auth/tests/support"
)

// The refresh route sets a new token, with name and role from the database.
func TestRefreshRoute(t *testing.T) {
	cases := []struct {
		name       string
		projectURL string
		noToken    bool
		roleInDB   string
		wantStatus int
		wantRole   string
		wantSecure bool
	}{
		{"standard token, still valid", "", false, "", http.StatusOK, "user", false},
		{"standard token, https", "https://app.example", false, "", http.StatusOK, "user", true},
		{"no token", "", true, "", http.StatusUnauthorized, "", false},
		{"admin changed anna's role to guest", "", false, "guest", http.StatusOK, "guest", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: standard users, anna's open session; the situation of the case
			var opts []support.Option
			if tc.projectURL != "" {
				opts = append(opts, support.WithEnv("PROJECT_URL", tc.projectURL))
			}
			a := support.Start(t, opts...)
			if tc.roleInDB != "" {
				if _, err := a.Pool.Exec(context.Background(), "UPDATE users SET role = $1 WHERE id = $2", tc.roleInDB, tokentest.Anna.ID); err != nil {
					t.Fatal(err)
				}
			}
			token := support.Token(tokentest.Anna, tokentest.AnnaSession, -time.Minute)
			if tc.noToken {
				token = ""
			}

			// when
			w := a.Refresh(token)

			// then
			if w.Code != tc.wantStatus {
				t.Fatalf("status %d, want %d", w.Code, tc.wantStatus)
			}
			if tc.wantStatus != http.StatusOK {
				return
			}
			body := support.Body(t, w)
			if body["user_id"] != tokentest.Anna.ID || body["name"] != "anna" || body["role"] != tc.wantRole {
				t.Fatalf("body %v", body)
			}
			renewed := checkTokenCookie(t, w, tc.wantSecure)
			claims, old := support.Claims(t, renewed), support.Claims(t, token)
			if claims["exp"].(float64) <= old["exp"].(float64) {
				t.Fatalf("new exp %v not later than %v", claims["exp"], old["exp"])
			}
			if claims["role"] != tc.wantRole {
				t.Fatalf("new token role %v, want %s", claims["role"], tc.wantRole)
			}
		})
	}
}

// Logout ends the session and clears the cookie; every logout gets the same answer.
func TestLogout(t *testing.T) {
	std := func() string { return support.StandardToken() }
	cases := []struct {
		name          string
		token         func() string
		endBefore     bool
		databaseDown  bool
		wantRefreshOK bool
	}{
		{"with standard token", std, false, false, false},
		{"without token", func() string { return "" }, false, false, true},
		{"with standard token, session already ended", std, true, false, false},
		{"same sid, signed with KX", func() string {
			return tokentest.SignWithKid(tokentest.KX, "k1", tokentest.For(tokentest.Anna, tokentest.AnnaSession).IssuedAt(time.Now()))
		}, false, false, true},
		{"with standard token, database of the auth service unreachable", std, false, true, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: standard users; anna's open session; the reference answer of a successful logout
			ref := support.Start(t)
			success := ref.Do(http.MethodPost, "/auth/logout", nil, support.StandardToken(), "")
			a := support.Start(t)
			if tc.endBefore {
				a.Do(http.MethodPost, "/auth/logout", nil, support.StandardToken(), "")
			}
			if tc.databaseDown {
				a.Close() // the service loses its database
			}

			// when
			w := a.Do(http.MethodPost, "/auth/logout", nil, tc.token(), "")

			// then
			if tc.databaseDown {
				sessionStaysOpen(t, a, w)
				return
			}
			if w.Code != success.Code || w.Body.String() != success.Body.String() {
				t.Fatalf("answer %d %q, want %d %q", w.Code, w.Body.String(), success.Code, success.Body.String())
			}
			if c := support.TokenCookie(w); c == nil || c.MaxAge >= 0 {
				t.Fatalf("cookie not cleared: %+v", c)
			}
			refresh := a.Refresh(support.StandardToken())
			if ok := refresh.Code == http.StatusOK; ok != tc.wantRefreshOK {
				t.Fatalf("refresh afterwards %d, want ok = %v", refresh.Code, tc.wantRefreshOK)
			}
		})
	}
}

// sessionStaysOpen: the logout answered 503 without setting or clearing the cookie; once the database is reachable
// again (the service started anew on it), anna's session renews.
func sessionStaysOpen(t *testing.T, a *support.App, w *httptest.ResponseRecorder) {
	t.Helper()
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("status %d, want 503", w.Code)
	}
	if c := support.TokenCookie(w); c != nil {
		t.Fatalf("cookie set or cleared: %+v", c)
	}
	again := support.Start(t, support.OnDatabase(a.Pool))
	if got := again.Refresh(support.StandardToken()).Code; got != http.StatusOK {
		t.Fatalf("refresh with the database back %d, want 200", got)
	}
}

// changePasswordSecret is the new password of the cases of TestChangePassword.
const changePasswordSecret = "anna-neu-geheim-2027"

// changePasswordCase is a case of TestChangePassword with the checks of its outcome.
type changePasswordCase struct {
	name           string
	current, next  string
	extra          bool // body names gast's user ID in addition
	failuresBefore int
	wantStatus     int
	then           func(t *testing.T, a *support.App, w *httptest.ResponseRecorder, tc changePasswordCase, tokenA, tokenB string)
}

// newPasswordOnly: session A renews, B does not; anna signs in only with the new password; gast's password is
// unchanged.
func newPasswordOnly(t *testing.T, a *support.App, _ *httptest.ResponseRecorder, tc changePasswordCase, tokenA, tokenB string) {
	t.Helper()
	if a.Refresh(tokenA).Code != http.StatusOK {
		t.Error("refresh with A failed")
	}
	if a.Refresh(tokenB).Code != http.StatusUnauthorized {
		t.Error("refresh with B did not fail")
	}
	if a.Login("anna", changePasswordSecret, "198.51.100.1").Code != http.StatusOK {
		t.Error("login with new password failed")
	}
	if a.Login("anna", tokentest.Anna.Secret, "198.51.100.1").Code != http.StatusUnauthorized {
		t.Error("login with old password did not fail")
	}
	if tc.extra && a.Login("gast", tokentest.Gast.Secret, "198.51.100.1").Code != http.StatusOK {
		t.Error("gast's password changed")
	}
}

// nothingChangedAndCounted: the old password and session B stay; the failure counts for the login brake.
func nothingChangedAndCounted(t *testing.T, a *support.App, _ *httptest.ResponseRecorder, _ changePasswordCase, _, tokenB string) {
	t.Helper()
	if a.Login("anna", tokentest.Anna.Secret, "198.51.100.1").Code != http.StatusOK {
		t.Error("login with old password failed")
	}
	if a.Refresh(tokenB).Code != http.StatusOK {
		t.Error("refresh with B failed")
	}
	for range 4 {
		a.Login("anna", "falsch-falsch-falsch", "")
	}
	if got := a.Login("anna", tokentest.Anna.Secret, "").Code; got != http.StatusTooManyRequests {
		t.Errorf("login after 1 + 4 failures %d, want 429", got)
	}
}

// lockedButOtherAddressSignsIn: session B stays; the old password still signs in from another address.
func lockedButOtherAddressSignsIn(t *testing.T, a *support.App, _ *httptest.ResponseRecorder, _ changePasswordCase, _, tokenB string) {
	t.Helper()
	if a.Refresh(tokenB).Code != http.StatusOK {
		t.Error("refresh with B failed")
	}
	if a.Login("anna", tokentest.Anna.Secret, "198.51.100.1").Code != http.StatusOK {
		t.Error("login with old password from another address failed")
	}
}

// rejectedTooShort: the reason is too_short; the old password and session B stay.
func rejectedTooShort(t *testing.T, a *support.App, w *httptest.ResponseRecorder, _ changePasswordCase, _, tokenB string) {
	t.Helper()
	if support.Body(t, w)["reason"] != "too_short" {
		t.Errorf("reason %v, want too_short", support.Body(t, w)["reason"])
	}
	if a.Login("anna", tokentest.Anna.Secret, "198.51.100.1").Code != http.StatusOK {
		t.Error("login with old password failed")
	}
	if a.Refresh(tokenB).Code != http.StatusOK {
		t.Error("refresh with B failed")
	}
}

// changePasswordGiven starts the service with anna's two open sessions A and B, the failed logins before and the
// body of the case.
func changePasswordGiven(t *testing.T, tc changePasswordCase) (a *support.App, tokenA, tokenB string, body map[string]any) {
	t.Helper()
	a = support.Start(t)
	support.OpenSession(t, a.Pool, tokentest.Anna.ID, tokentest.AnnaSession2, time.Now().Add(-time.Hour))
	tokenA = support.StandardToken()
	tokenB = support.Token(tokentest.Anna, tokentest.AnnaSession2, 0)
	for range tc.failuresBefore {
		a.Login("anna", "falsch-falsch-falsch", "")
	}
	body = map[string]any{"current_password": tc.current, "new_password": tc.next}
	if tc.extra {
		body["user_id"] = tokentest.Gast.ID
	}
	return a, tokenA, tokenB, body
}

// unknownFieldNothingChanged: the answer is invalid_request; anna's old password, session B and gast's password stay;
// the request was no failed attempt: after 4 failures from the same address the next login with the right password
// succeeds.
func unknownFieldNothingChanged(t *testing.T, a *support.App, w *httptest.ResponseRecorder, _ changePasswordCase, _, tokenB string) {
	t.Helper()
	if code := support.Body(t, w)["error"]; code != "invalid_request" {
		t.Errorf("error %v, want invalid_request", code)
	}
	for range 4 {
		a.Login("anna", "falsch-falsch-falsch", "")
	}
	if got := a.Login("anna", tokentest.Anna.Secret, "").Code; got != http.StatusOK {
		t.Errorf("login with old password after 4 failures %d, want 200", got)
	}
	if a.Refresh(tokenB).Code != http.StatusOK {
		t.Error("refresh with B failed")
	}
	if a.Login("gast", tokentest.Gast.Secret, "198.51.100.1").Code != http.StatusOK {
		t.Error("gast's password changed")
	}
}

// sessionBStays: session B still renews.
func sessionBStays(t *testing.T, a *support.App, _ *httptest.ResponseRecorder, _ changePasswordCase, _, tokenB string) {
	t.Helper()
	if a.Refresh(tokenB).Code != http.StatusOK {
		t.Error("refresh with B failed")
	}
}

// 015 TC-003 (ersetzt 006 TC-030) — changing the own password ends every other session; failures count for the login
// brake; a body with a field beyond the contract is refused and counts for nothing (S-004, S-005).
func TestTC015_003_ChangePassword(t *testing.T) {
	cases := []changePasswordCase{
		{"right current, valid new", tokentest.Anna.Secret, changePasswordSecret, false, 0, http.StatusOK, newPasswordOnly},
		{"right current, valid new, body names gast", tokentest.Anna.Secret, changePasswordSecret, true, 0, http.StatusBadRequest, unknownFieldNothingChanged},
		{"wrong current", "falsch-falsch-falsch", changePasswordSecret, false, 0, http.StatusUnauthorized, nothingChangedAndCounted},
		{"right current after 5 failures", tokentest.Anna.Secret, changePasswordSecret, false, 5, http.StatusTooManyRequests, lockedButOtherAddressSignsIn},
		{"right current, valid new, extra field, after 5 failures", tokentest.Anna.Secret, changePasswordSecret, true, 5, http.StatusBadRequest, sessionBStays},
		{"new 11 characters", tokentest.Anna.Secret, "kurz-11-zei", false, 0, http.StatusUnprocessableEntity, rejectedTooShort},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: standard users; anna has two open sessions A and B
			a, tokenA, tokenB, body := changePasswordGiven(t, tc)

			// when
			w := a.Do(http.MethodPost, "/auth/password", body, tokenA, "")

			// then
			if w.Code != tc.wantStatus {
				t.Fatalf("status %d, want %d", w.Code, tc.wantStatus)
			}
			tc.then(t, a, w, tc, tokenA, tokenB)
		})
	}
}

// The auth service checks the token itself on every route that needs one.
func TestAuthServiceChecksTokenItself(t *testing.T) {
	kx := func(u tokentest.User, sid string) string {
		return tokentest.SignWithKid(tokentest.KX, "k1", tokentest.For(u, sid).IssuedAt(time.Now()))
	}
	cases := []struct {
		name       string
		method     string
		path       string
		token      func() string
		body       any
		wantStatus int
	}{
		{"own user, standard token", http.MethodGet, "/auth/me", support.StandardToken, nil, http.StatusOK},
		{"own user, no token", http.MethodGet, "/auth/me", func() string { return "" }, nil, http.StatusUnauthorized},
		{"own user, signed with KX", http.MethodGet, "/auth/me", func() string { return kx(tokentest.Anna, tokentest.AnnaSession) }, nil, http.StatusUnauthorized},
		{"own user, expired 1 s", http.MethodGet, "/auth/me", func() string {
			return tokentest.Sign(tokentest.K1, tokentest.For(tokentest.Anna, tokentest.AnnaSession).IssuedAt(time.Now().Add(-tokentest.TokenTTL-time.Second)))
		}, nil, http.StatusUnauthorized},
		{"change password, no token", http.MethodPost, "/auth/password", func() string { return "" },
			map[string]string{"current_password": tokentest.Anna.Secret, "new_password": "anna-neu-geheim-2027"}, http.StatusUnauthorized},
		{"user list, admin token signed with KX", http.MethodGet, "/auth/users", func() string { return kx(tokentest.Admin, tokentest.AdminSession) }, nil, http.StatusUnauthorized},
		// TC-017 — guard: every route only for admin answers 401 without a token (S-025).
		{"user list, no token", http.MethodGet, "/auth/users", func() string { return "" }, nil, http.StatusUnauthorized},
		{"create user, no token", http.MethodPost, "/auth/users", func() string { return "" }, nil, http.StatusUnauthorized},
		{"change role, no token", http.MethodPost, "/auth/users/" + tokentest.Anna.ID + "/role", func() string { return "" }, nil, http.StatusUnauthorized},
		{"deactivate, no token", http.MethodPost, "/auth/users/" + tokentest.Anna.ID + "/deactivate", func() string { return "" }, nil, http.StatusUnauthorized},
		{"reactivate, no token", http.MethodPost, "/auth/users/" + tokentest.Bernd.ID + "/reactivate", func() string { return "" }, nil, http.StatusUnauthorized},
		{"reset password, no token", http.MethodPost, "/auth/users/" + tokentest.Anna.ID + "/password", func() string { return "" }, nil, http.StatusUnauthorized},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: standard users; anna has an open session
			a := support.Start(t)

			// when
			w := a.Do(tc.method, tc.path, tc.body, tc.token(), "")

			// then
			if w.Code != tc.wantStatus {
				t.Fatalf("status %d, want %d", w.Code, tc.wantStatus)
			}
			if tc.wantStatus == http.StatusOK {
				body := support.Body(t, w)
				if body["user_id"] != tokentest.Anna.ID || body["name"] != "anna" || body["role"] != "user" {
					t.Fatalf("body %v", body)
				}
			}
			if tc.path == "/auth/password" && a.Login("anna", tokentest.Anna.Secret, "").Code != http.StatusOK {
				t.Fatal("anna's password changed")
			}
		})
	}
}
