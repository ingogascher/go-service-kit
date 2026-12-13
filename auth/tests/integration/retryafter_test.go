package integration

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/ingogascher/go-service-kit/tokencheck/tokentest"

	"github.com/ingogascher/go-service-kit/auth/internal/shared/passwords"
	"github.com/ingogascher/go-service-kit/auth/tests/support"
)

// fiveFailuresOfAnna: five logins of anna from the default address with a wrong password.
func fiveFailuresOfAnna(a *support.App) {
	for range 5 {
		a.Login("anna", "falsch-falsch-falsch", "")
	}
}

// allLoginSlotsTaken starts the service with one login slot, taken by a login of anna held in the password check;
// it is released when the test ends.
func allLoginSlotsTaken(t *testing.T) *support.App {
	t.Helper()
	h := &heldHasher{Hasher: passwords.NewArgon2id(), entered: make(chan struct{}), release: make(chan struct{})}
	a := support.Start(t, support.WithEnv("AUTH_LOGIN_MAX_CONCURRENT", "1"), support.WithHasher(h))
	done := make(chan struct{})
	go func() { a.Login("anna", tokentest.Anna.Secret, ""); close(done) }()
	<-h.entered
	t.Cleanup(func() { close(h.release); <-done })
	return a
}

// 015 TC-010 — every 429 of the login brake carries Retry-After, no other answer does (S-020).
func TestTC015_010_RetryAfterOnTheAnswersOfTheAuthService(t *testing.T) {
	cases := []struct {
		name           string
		given          func(t *testing.T) *support.App
		request        func(a *support.App) *httptest.ResponseRecorder
		wantStatus     int
		wantRetryAfter bool
	}{
		{"5 failures of anna from A; login of anna from A", func(t *testing.T) *support.App {
			a := support.Start(t)
			fiveFailuresOfAnna(a)
			return a
		}, func(a *support.App) *httptest.ResponseRecorder {
			return a.Login("anna", tokentest.Anna.Secret, "")
		}, http.StatusTooManyRequests, true},
		{"5 failures of anna from A; anna changes her password from A", func(t *testing.T) *support.App {
			a := support.Start(t)
			fiveFailuresOfAnna(a)
			return a
		}, func(a *support.App) *httptest.ResponseRecorder {
			return a.Do(http.MethodPost, "/auth/password",
				map[string]string{"current_password": tokentest.Anna.Secret, "new_password": changePasswordSecret}, support.StandardToken(), "")
		}, http.StatusTooManyRequests, true},
		{"login of anna with a wrong password", func(t *testing.T) *support.App {
			return support.Start(t)
		}, func(a *support.App) *httptest.ResponseRecorder {
			return a.Login("anna", "falsch-falsch-falsch", "")
		}, http.StatusUnauthorized, false},
		{"login while every slot of concurrent logins is taken", allLoginSlotsTaken,
			func(a *support.App) *httptest.ResponseRecorder {
				return a.Login("anna", tokentest.Anna.Secret, "")
			}, http.StatusServiceUnavailable, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: standard users; the situation of the case
			a := tc.given(t)

			// when
			w := tc.request(a)

			// then
			if w.Code != tc.wantStatus {
				t.Fatalf("status %d, want %d", w.Code, tc.wantStatus)
			}
			values := w.Header().Values("Retry-After")
			if !tc.wantRetryAfter {
				if len(values) != 0 {
					t.Fatalf("Retry-After %v, want none", values)
				}
				return
			}
			if len(values) != 1 {
				t.Fatalf("Retry-After %v, want one value", values)
			}
			if seconds, err := strconv.Atoi(values[0]); err != nil || seconds < 1 || seconds > 900 {
				t.Fatalf("Retry-After %q, want a whole number from 1 to 900", values[0])
			}
		})
	}
}
