package unit

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/ingogascher/go-service-kit/tokencheck"
	"github.com/ingogascher/go-service-kit/tokencheck/tokentest"

	"github.com/ingogascher/go-service-kit/auth/internal/features/refresh"
	"github.com/ingogascher/go-service-kit/auth/internal/shared/tokens"
)

// sessionStore is the session data of a case, without database.
type sessionStore map[string]refresh.Session

func (s sessionStore) Session(_ context.Context, id string) (refresh.Session, error) {
	session, ok := s[id]
	if !ok {
		return refresh.Session{}, refresh.ErrNotFound
	}
	return session, nil
}

func annaSession(loginAgo time.Duration) refresh.Session {
	return refresh.Session{UserID: tokentest.Anna.ID, CreatedAt: tokentest.Now.Add(-loginAgo), UserName: "anna",
		UserRole: tokencheck.RoleUser, UserActive: true}
}

// Renewing only with an open session of an active user within the maximum age and the idle timeout.
func TestRefreshRules(t *testing.T) {
	std := tokentest.Standard()
	open := annaSession(time.Hour)
	ended, inactive, ofGast := open, open, open
	ended.Ended = true
	inactive.UserActive = false
	ofGast.UserID, ofGast.UserName, ofGast.UserRole = tokentest.Gast.ID, "gast", tokencheck.RoleGuest
	cases := []struct {
		name      string
		session   *refresh.Session // nil: unknown sid
		maxAge    time.Duration
		token     string
		wantRenew bool
	}{
		{"open, login 1 h ago", &open, 0, tokentest.Sign(tokentest.K1, std), true},
		{"open, login exactly 7 days ago", ptr(annaSession(7 * 24 * time.Hour)), 0, tokentest.Sign(tokentest.K1, std), true},
		{"open, login 7 days + 1 s ago", ptr(annaSession(7*24*time.Hour + time.Second)), 0, tokentest.Sign(tokentest.K1, std), false},
		{"max age 1 day, login 1 day + 1 s ago", ptr(annaSession(24*time.Hour + time.Second)), 24 * time.Hour, tokentest.Sign(tokentest.K1, std), false},
		{"ended", &ended, 0, tokentest.Sign(tokentest.K1, std), false},
		{"unknown sid", nil, 0, tokentest.Sign(tokentest.K1, std), false},
		{"anna deactivated", &inactive, 0, tokentest.Sign(tokentest.K1, std), false},
		{"signed with KX", &open, 0, tokentest.SignWithKid(tokentest.KX, "k1", std), false},
		{"session of gast, token of anna", &ofGast, 0, tokentest.Sign(tokentest.K1, std), false},
		{"expired 60 min", &open, 0, tokentest.Sign(tokentest.K1, std.ExpiredFor(60*time.Minute)), true},
		{"expired 60 min + 1 s", &open, 0, tokentest.Sign(tokentest.K1, std.ExpiredFor(60*time.Minute+time.Second)), false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: the session of the case as data; known key K1; max age 7 days, idle timeout 60 min unless set
			store := sessionStore{}
			if tc.session != nil {
				store[tokentest.AnnaSession] = *tc.session
			}
			clock := tokentest.NewClock()
			verifier := tokencheck.NewVerifier(tokentest.NewSource(tokentest.K1), tokencheck.Config{Issuer: tokentest.Issuer, Now: clock.Now})
			if err := verifier.LoadKeys(context.Background()); err != nil {
				t.Fatal(err)
			}
			issuer := tokens.NewIssuer(tokens.Key{ID: tokentest.K1.ID, Private: tokentest.K1.Private}, tokentest.Issuer, 30*time.Minute, clock.Now)
			rules := refresh.Rules{MaxAge: 7 * 24 * time.Hour, IdleTimeout: 60 * time.Minute}
			if tc.maxAge != 0 {
				rules.MaxAge = tc.maxAge
			}
			service := refresh.NewService(store, verifier, issuer, rules, clock.Now)

			// when
			result, err := service.Refresh(context.Background(), tc.token)

			// then
			if tc.wantRenew {
				if err != nil || result.Token == "" {
					t.Fatalf("want renewed, got %v", err)
				}
				return
			}
			if !errors.Is(err, refresh.ErrRejected) {
				t.Fatalf("want rejected, got %v", err)
			}
		})
	}
}

func ptr[T any](v T) *T { return &v }
