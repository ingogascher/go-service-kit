package tokencheck_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ingogascher/go-service-kit/gateway"
	"github.com/ingogascher/go-service-kit/jsonhttp"
	"github.com/ingogascher/go-service-kit/tokencheck"
	"github.com/ingogascher/go-service-kit/tokencheck/tokentest"
)

const idleTimeout = 60 * time.Minute

// tokenExpiry is the expiry of the token the cookie carries.
var tokenExpiry = tokentest.Now.Add(tokentest.TokenTTL)

// answerCase is a case of TestCookieIdentityHealthAndUnknownPaths: what the building block writes and the check of
// the answer.
type answerCase struct {
	name       string
	projectURL string
	act        func(w http.ResponseWriter, cookies gateway.Cookies)
	check      func(t *testing.T, w *httptest.ResponseRecorder, secure bool)
}

func setTokenCookie(w http.ResponseWriter, cookies gateway.Cookies) {
	cookies.Set(w.Header(), "token-value", tokenExpiry)
}

func clearTokenCookie(w http.ResponseWriter, cookies gateway.Cookies) {
	cookies.Clear(w.Header())
}

func writeIdentity(w http.ResponseWriter, _ gateway.Cookies) {
	id := tokencheck.Identity{UserID: tokentest.Anna.ID, Name: tokentest.Anna.Name, Role: tokencheck.RoleUser,
		SessionID: tokentest.AnnaSession, ExpiresAt: tokenExpiry}
	jsonhttp.Write(w, http.StatusOK, id.Body())
}

func get(path string) func(w http.ResponseWriter, _ gateway.Cookies) {
	return func(w http.ResponseWriter, _ gateway.Cookies) {
		jsonhttp.NewServeMux().ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
	}
}

// onlyTokenCookie is the one cookie of the answer; it must carry the token cookie's name.
func onlyTokenCookie(t *testing.T, w *httptest.ResponseRecorder) *http.Cookie {
	t.Helper()
	cookies := w.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != gateway.CookieName {
		t.Fatalf("cookies %+v, want one %s", cookies, gateway.CookieName)
	}
	return cookies[0]
}

// checkAttributes: Path /, HttpOnly, SameSite=Lax, Secure only on https.
func checkAttributes(t *testing.T, c *http.Cookie, secure bool) {
	t.Helper()
	if c.Path != "/" || !c.HttpOnly || c.SameSite != http.SameSiteLaxMode || c.Secure != secure {
		t.Errorf("cookie %+v, want Path /, HttpOnly, SameSite=Lax, Secure=%v", c, secure)
	}
}

// tokenCookieSet: the cookie carries the token and lasts until the token's expiry plus the idle timeout.
func tokenCookieSet(t *testing.T, w *httptest.ResponseRecorder, secure bool) {
	c := onlyTokenCookie(t, w)
	checkAttributes(t, c, secure)
	end := tokenExpiry.Add(idleTimeout)
	if c.Value != "token-value" || !c.Expires.Equal(end) || c.MaxAge != int(end.Sub(tokentest.Now).Seconds()) {
		t.Errorf("cookie %+v, want the token until %v (max-age %d)", c, end, int(end.Sub(tokentest.Now).Seconds()))
	}
}

// tokenCookieCleared: the cookie is empty and expires at once.
func tokenCookieCleared(t *testing.T, w *httptest.ResponseRecorder, secure bool) {
	c := onlyTokenCookie(t, w)
	checkAttributes(t, c, secure)
	if c.Value != "" || c.MaxAge >= 0 {
		t.Errorf("cookie %+v, want empty and expired at once", c)
	}
}

// identityWritten: 200, JSON with exactly user ID, name and role.
func identityWritten(t *testing.T, w *httptest.ResponseRecorder, _ bool) {
	if w.Code != http.StatusOK {
		t.Fatalf("status %d, want 200", w.Code)
	}
	var body map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("body %q: %v", w.Body.String(), err)
	}
	want := map[string]any{"user_id": tokentest.Anna.ID, "name": tokentest.Anna.Name, "role": "user"}
	if len(body) != len(want) || body["user_id"] != want["user_id"] || body["name"] != want["name"] || body["role"] != want["role"] {
		t.Errorf("body %v, want %v", body, want)
	}
}

func status(want int) func(t *testing.T, w *httptest.ResponseRecorder, _ bool) {
	return func(t *testing.T, w *httptest.ResponseRecorder, _ bool) {
		if w.Code != want {
			t.Errorf("status %d, want %d", w.Code, want)
		}
	}
}

// What the building block writes for every service: the token cookie, the identity answer, health and unknown paths.
func TestCookieIdentityHealthAndUnknownPaths(t *testing.T) {
	cases := []answerCase{
		{"set the token cookie on http", "http://localhost:8080", setTokenCookie, tokenCookieSet},
		{"set the token cookie on https", "https://app.example", setTokenCookie, tokenCookieSet},
		{"clear the token cookie on https", "https://app.example", clearTokenCookie, tokenCookieCleared},
		{"write the identity of a user", "http://localhost:8080", writeIdentity, identityWritten},
		{"GET health", "http://localhost:8080", get("/healthz"), status(http.StatusOK)},
		{"GET an unknown path", "http://localhost:8080", get("/nicht/eingetragen"), status(http.StatusNotFound)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: the building block with the project address of the case and an idle timeout of 60 min
			secure := strings.HasPrefix(tc.projectURL, "https:")
			cookies := gateway.Cookies{Secure: secure, IdleTimeout: idleTimeout, Now: func() time.Time { return tokentest.Now }}
			w := httptest.NewRecorder()

			// when
			tc.act(w, cookies)

			// then
			tc.check(t, w, secure)
		})
	}
}
