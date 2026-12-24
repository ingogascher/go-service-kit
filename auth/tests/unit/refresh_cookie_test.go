package unit

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/ingogascher/go-service-kit/tokencheck"
	"github.com/ingogascher/go-service-kit/tokencheck/tokentest"

	"github.com/ingogascher/go-service-kit/auth/internal/features/refresh"
)

// failingStore is a session store whose database is unreachable.
type failingStore struct{}

func (failingStore) Session(context.Context, string) (refresh.Session, error) {
	return refresh.Session{}, errors.New("database unreachable")
}

// 052 TC-003 — a refused renewal clears the cookie, a failed one leaves it (S-006).
func TestTC052_003_RefusedRenewalClearsTheCookie(t *testing.T) {
	ended := annaSession(time.Hour)
	ended.Ended = true
	cases := []struct {
		name    string
		store   refresh.Store
		status  int
		cleared bool
	}{
		{"session ended", sessionStore{tokentest.AnnaSession: ended}, http.StatusUnauthorized, true},
		{"database unreachable", failingStore{}, http.StatusServiceUnavailable, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: a client with a token cookie
			verifier := tokencheck.NewVerifier(tokentest.NewSource(tokentest.K1), tokencheck.Config{Issuer: tokentest.Issuer,
				Now: tokentest.NewClock().Now})
			if err := verifier.LoadKeys(t.Context()); err != nil {
				t.Fatal(err)
			}
			h := &refresh.Handler{Service: refresh.NewService(tc.store, verifier, nil, refresh.Rules{MaxAge: 7 * 24 * time.Hour, IdleTimeout: time.Hour},
				func() time.Time { return tokentest.Now }), Cookies: tokencheck.Cookies{IdleTimeout: time.Hour}, Logger: slog.New(slog.DiscardHandler)}
			r := httptest.NewRequest(http.MethodPost, "/auth/refresh", nil)
			tokencheck.AddCookie(r, tokentest.Sign(tokentest.K1, tokentest.Standard()))
			w := httptest.NewRecorder()

			// when
			h.ServeHTTP(w, r)

			// then
			cookies := w.Result().Cookies() //nolint:bodyclose // recorder
			cleared := len(cookies) == 1 && cookies[0].Name == tokencheck.CookieName && cookies[0].MaxAge < 0
			if w.Code != tc.status || cleared != tc.cleared || (!tc.cleared && len(cookies) != 0) {
				t.Errorf("status %d, cookies %v, want %d, cleared %v", w.Code, cookies, tc.status, tc.cleared)
			}
		})
	}
}
