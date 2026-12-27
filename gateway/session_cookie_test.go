package gateway_test

import (
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/ingogascher/go-service-kit/tokencheck/tokentest"

	"github.com/ingogascher/go-service-kit/gateway"
	"github.com/ingogascher/go-service-kit/gateway/internal/support"
)

// What the browser gets for its token cookie.
const (
	cookieKept    = "unchanged"
	cookieSet     = "set"
	cookieCleared = "cleared"
)

const (
	refreshPath = "/auth/refresh"
	logoutPath  = "/auth/logout"
)

// sessionCase is a case of TestTC056_004: the request of the browser, the answer of the auth service and what the
// browser gets.
type sessionCase struct {
	name         string
	method, path string
	expired      bool // the token in the cookie expired 1 s ago
	noCookie     bool
	projectURL   string // "": http://localhost:8080
	answer       support.Answer
	authDown     bool
	wantStatus   int
	wantBody     map[string]any // nil: not checked, only that nothing of the answer of the auth service is in it
	wantCookie   string
}

func sessionCases() []sessionCase {
	identity := map[string]any{"user_id": tokentest.Anna.ID, "name": "anna", "role": "user", "must_change_password": false}
	refused := map[string]any{"error": "invalid_token"}
	unavailable := map[string]any{"error": "unavailable"}
	withToken := support.Answer{Status: http.StatusOK, Body: support.SignedIn(support.T2)}
	withoutToken := support.Answer{Status: http.StatusOK, Body: identity}
	refusal := support.Answer{Status: http.StatusUnauthorized, Body: refused}
	failure := support.Answer{Status: http.StatusServiceUnavailable, Body: unavailable}
	done := support.Answer{Status: http.StatusNoContent}
	post := http.MethodPost
	return []sessionCase{
		{name: "login, 200 with token", method: post, path: loginPath, answer: withToken, wantStatus: 200, wantBody: identity, wantCookie: cookieSet},
		{name: "login on https, 200 with token", method: post, path: loginPath, projectURL: "https://app.example", answer: withToken, wantStatus: 200, wantBody: identity, wantCookie: cookieSet},
		{name: "login, 200 without token", method: post, path: loginPath, answer: withoutToken, wantStatus: 502, wantCookie: cookieKept},
		{name: "login, 401", method: post, path: loginPath, answer: refusal, wantStatus: 401, wantBody: refused, wantCookie: cookieKept},
		{name: "refresh with expired token, 200 with token", method: post, path: refreshPath, expired: true, answer: withToken, wantStatus: 200, wantBody: identity, wantCookie: cookieSet},
		{name: "refresh on https, 401", method: post, path: refreshPath, projectURL: "https://app.example", answer: refusal, wantStatus: 401, wantBody: refused, wantCookie: cookieCleared},
		{name: "refresh, 503", method: post, path: refreshPath, answer: failure, wantStatus: 503, wantBody: unavailable, wantCookie: cookieKept},
		{name: "refresh, unreachable", method: post, path: refreshPath, authDown: true, wantStatus: 502, wantCookie: cookieKept},
		{name: "logout with expired token, 204", method: post, path: logoutPath, expired: true, answer: done, wantStatus: 204, wantCookie: cookieCleared},
		{name: "logout, 503", method: post, path: logoutPath, answer: failure, wantStatus: 503, wantBody: unavailable, wantCookie: cookieKept},
		{name: "logout without cookie, 204", method: post, path: logoutPath, noCookie: true, answer: done, wantStatus: 204, wantCookie: cookieCleared},
		{name: "silent renewal, 200 without token", method: http.MethodGet, path: examplePath, expired: true, answer: withoutToken, wantStatus: 503, wantCookie: cookieKept},
	}
}

// request is the request of the browser and the token in its cookie ("" none).
func (tc sessionCase) request() (*http.Request, string) {
	token := support.StandardToken
	switch {
	case tc.noCookie:
		token = ""
	case tc.expired:
		token = tokentest.Sign(tokentest.K1, tokentest.Standard().ExpiredFor(time.Second))
	}
	r := support.Request(tc.method, tc.path, token, nil)
	if tc.projectURL != "" {
		r.Header.Set("Origin", tc.projectURL)
	}
	return r, token
}

// 056 TC-004 (ersetzt 006 TC-066, die Zeilen zum Cookie) — the gateway makes the token cookie out of the answer of the auth service and never shows the token to
// the browser; renewal and logout get the token of the cookie as bearer token (S-007, S-008, S-009).
func TestTC056_004_CookieFromTheAnswerOfTheAuthService(t *testing.T) {
	for _, tc := range sessionCases() {
		t.Run(tc.name, func(t *testing.T) {
			// given: the auth service answers as in the case; the browser has the token cookie of the case
			s := support.NewGateway(t, support.WithConfig(func(c *gateway.Config) {
				if tc.projectURL != "" {
					c.ProjectURL, _ = url.Parse(tc.projectURL)
				}
			}))
			s.Auth.LoginAnswer, s.Auth.RefreshAnswer, s.Auth.LogoutAnswer = tc.answer, tc.answer, tc.answer
			if tc.authDown {
				s.Auth.Server.Close()
			}
			r, token := tc.request()

			// when
			w := s.Do(r)

			// then
			if w.Code != tc.wantStatus {
				t.Errorf("status %d, want %d", w.Code, tc.wantStatus)
			}
			checkBrowserBody(t, w.Body.String(), tc.wantBody)
			checkBrowserCookie(t, w, tc.wantCookie, tc.projectURL)
			if tc.path != loginPath && !tc.authDown {
				checkBearer(t, s.Auth.Requests(), token)
			}
		})
	}
}

// checkBrowserBody: the body is exactly want; without want nothing of the user is in it. It never carries a token.
func checkBrowserBody(t *testing.T, body string, want map[string]any) {
	t.Helper()
	if strings.Contains(body, support.T2) || strings.Contains(body, "access_token") {
		t.Error("the body carries the token")
	}
	if want == nil {
		if strings.Contains(body, tokentest.Anna.ID) {
			t.Errorf("body %q carries the answer of the auth service", body)
		}
		return
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(body), &got); err != nil || !maps.Equal(got, want) {
		t.Errorf("%d fields in the body (%v), want exactly %v", len(got), err, want)
	}
}

// checkBrowserCookie: the token cookie is unchanged, set to T2 (until its expiry plus 60 min) or cleared.
func checkBrowserCookie(t *testing.T, w *httptest.ResponseRecorder, want, projectURL string) {
	t.Helper()
	c := support.TokenCookie(w)
	if want == cookieKept {
		if c != nil {
			t.Errorf("cookie set (max-age %d), want it unchanged", c.MaxAge)
		}
		return
	}
	if c == nil {
		t.Errorf("no cookie in the answer, want it %s", want)
		return
	}
	if c.Path != "/" || !c.HttpOnly || c.SameSite != http.SameSiteLaxMode || c.Secure != strings.HasPrefix(projectURL, "https:") {
		t.Errorf("cookie Path %q, HttpOnly %v, SameSite %v, Secure %v", c.Path, c.HttpOnly, c.SameSite, c.Secure)
	}
	if want == cookieCleared {
		if c.Value != "" || c.MaxAge >= 0 {
			t.Errorf("cookie not cleared (max-age %d)", c.MaxAge)
		}
		return
	}
	lasts := tokentest.TokenTTL + 60*time.Minute
	if c.Value != support.T2 || c.MaxAge != int(lasts.Seconds()) || !c.Expires.Equal(tokentest.Now.Add(lasts)) {
		t.Errorf("cookie with the new token %v, max-age %d, expires %v, want the new token for %v", c.Value == support.T2, c.MaxAge, c.Expires, lasts)
	}
}

// checkBearer: the auth service got one request, with the token as bearer token (none: no Authorization) and no cookie.
func checkBearer(t *testing.T, got []support.Recorded, token string) {
	t.Helper()
	want := ""
	if token != "" {
		want = "Bearer " + token
	}
	if len(got) != 1 || got[0].Header.Get("Authorization") != want || got[0].Header.Get("Cookie") != "" {
		t.Errorf("auth service: %d requests, want one with the token of the cookie as bearer token and no cookie", len(got))
	}
}
