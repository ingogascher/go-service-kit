package tokencheck_test

import (
	"context"
	"crypto/ed25519"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/ingogascher/go-service-kit/tokencheck"
	"github.com/ingogascher/go-service-kit/tokencheck/tokentest"
)

// verifierWith returns a verifier that knows the keys of src (loaded at the clock's time).
func verifierWith(t *testing.T, src *tokentest.Source, clock *tokentest.Clock) *tokencheck.Verifier {
	t.Helper()
	v := tokencheck.NewVerifier(src, tokencheck.Config{Issuer: tokentest.Issuer, Now: clock.Now})
	if err := v.LoadKeys(context.Background()); err != nil {
		t.Fatalf("given: keys not loaded: %v", err)
	}
	return v
}

// Every class of invalid token is rejected; an expired one is told apart for the gateway's refresh.
func TestVerifyRejectsEveryClassOfInvalidToken(t *testing.T) {
	std := tokentest.Standard()
	cases := []struct {
		name  string
		token string
		want  string // "valid", "expired", "invalid"
		role  tokencheck.Role
	}{
		{"standard token", tokentest.Sign(tokentest.K1, std), "valid", tokencheck.RoleUser},
		{"role admin", tokentest.Sign(tokentest.K1, std.With("role", "admin")), "valid", tokencheck.RoleAdmin},
		{"role guest", tokentest.Sign(tokentest.K1, std.With("role", "guest")), "valid", tokencheck.RoleGuest},
		{"payload changed", tokentest.Tamper(tokentest.Sign(tokentest.K1, std)), "invalid", ""},
		{"signed with KX, header names k1", tokentest.SignWithKid(tokentest.KX, "k1", std), "invalid", ""},
		{"algorithm none", tokentest.SignNone("k1", std), "invalid", ""},
		{"HS256 with K1's public key as secret", tokentest.SignHS256(tokentest.K1.Public, "k1", std), "invalid", ""},
		{"unknown key ID kx", tokentest.Sign(tokentest.KX, std), "invalid", ""},
		{"no key ID", tokentest.SignWithKid(tokentest.K1, "", std), "invalid", ""},
		{"foreign issuer", tokentest.Sign(tokentest.K1, std.With("iss", "someone-else")), "invalid", ""},
		{"sub not a UUID", tokentest.Sign(tokentest.K1, std.With("sub", "anna")), "invalid", ""},
		{"sub UUID upper case", tokentest.Sign(tokentest.K1, std.With("sub", "3F0C9A7E-1B2D-4E5F-8A9B-6C7D8E9F0A1B")), "invalid", ""},
		{"without name", tokentest.Sign(tokentest.K1, std.Without("name")), "invalid", ""},
		{"without sid", tokentest.Sign(tokentest.K1, std.Without("sid")), "invalid", ""},
		{"role superuser", tokentest.Sign(tokentest.K1, std.With("role", "superuser")), "invalid", ""},
		{"without role", tokentest.Sign(tokentest.K1, std.Without("role")), "invalid", ""},
		{"without exp", tokentest.Sign(tokentest.K1, std.Without("exp")), "invalid", ""},
		{"exp = now", tokentest.Sign(tokentest.K1, std.With("exp", tokentest.Now.Unix())), "expired", tokencheck.RoleUser},
		{"expired 1 s", tokentest.Sign(tokentest.K1, std.ExpiredFor(time.Second)), "expired", tokencheck.RoleUser},
		{"expired 61 min", tokentest.Sign(tokentest.K1, std.ExpiredFor(61*time.Minute)), "expired", tokencheck.RoleUser},
		{"garbage", "kein.token", "invalid", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: the verifier knows K1 and the issuer; reloading delivers only K1
			clock := tokentest.NewClock()
			v := verifierWith(t, tokentest.NewSource(tokentest.K1), clock)

			// when
			id, err := v.Verify(context.Background(), tc.token)

			// then
			switch tc.want {
			case "valid":
				if err != nil {
					t.Fatalf("want valid, got %v", err)
				}
				if id.UserID != tokentest.Anna.ID || id.Name != "anna" || id.Role != tc.role || id.SessionID != tokentest.AnnaSession {
					t.Fatalf("identity %+v", id)
				}
			case "expired":
				if !errors.Is(err, tokencheck.ErrExpired) {
					t.Fatalf("want expired, got %v", err)
				}
				if id.UserID != tokentest.Anna.ID || id.SessionID != tokentest.AnnaSession {
					t.Fatalf("expired token without identity: %+v", id)
				}
			default:
				if !errors.Is(err, tokencheck.ErrInvalid) {
					t.Fatalf("want invalid, got %v (%+v)", err, id)
				}
			}
		})
	}
}

// Keys are fetched again on an unknown key ID (at most once a minute, once a second without any key) and at the
// latest every 5 minutes; a key missing from the new set is no longer valid.
func TestVerifyFetchesKeysAgain(t *testing.T) {
	k1Token := tokentest.Sign(tokentest.K1, tokentest.Standard())
	k2Token := tokentest.Sign(tokentest.K2, tokentest.Standard())
	kxToken := tokentest.Sign(tokentest.KX, tokentest.Standard())
	cases := []struct {
		name        string
		initialKeys []tokentest.Key // keys at the first fetch; nil: the first fetch fails
		since       time.Duration   // time since that fetch
		sourceKeys  []tokentest.Key // what the source delivers now; nil: unreachable
		token       string
		want        string // "valid", "invalid", "nokeys"
		fetches     int
		abortedBy   string // a token whose check started a fetch and whose caller gave up meanwhile; "" none
	}{
		{"knows K1, token K2", []tokentest.Key{tokentest.K1}, 2 * time.Minute, []tokentest.Key{tokentest.K1, tokentest.K2}, k2Token, "valid", 1, ""},
		{"knows K1 K2, kx after 59 s", []tokentest.Key{tokentest.K1, tokentest.K2}, 59 * time.Second, []tokentest.Key{tokentest.K1, tokentest.K2}, kxToken, "invalid", 0, ""},
		{"knows K1 K2, kx after 60 s", []tokentest.Key{tokentest.K1, tokentest.K2}, 60 * time.Second, []tokentest.Key{tokentest.K1, tokentest.K2}, kxToken, "invalid", 1, ""},
		{"no key, failed 1 s ago, reachable now", nil, time.Second, []tokentest.Key{tokentest.K1, tokentest.K2}, k1Token, "valid", 1, ""},
		{"no key, failed 0.5 s ago", nil, 500 * time.Millisecond, []tokentest.Key{tokentest.K1, tokentest.K2}, k1Token, "nokeys", 0, ""},
		{"K1 removed, 4 min 59 s", []tokentest.Key{tokentest.K1, tokentest.K2}, 4*time.Minute + 59*time.Second, []tokentest.Key{tokentest.K2}, k1Token, "valid", 0, ""},
		{"K1 removed, 5 min 1 s", []tokentest.Key{tokentest.K1, tokentest.K2}, 5*time.Minute + time.Second, []tokentest.Key{tokentest.K2}, k1Token, "invalid", 1, ""},
		{"knows K1, 5 min 1 s, unreachable", []tokentest.Key{tokentest.K1}, 5*time.Minute + time.Second, nil, k1Token, "valid", 1, ""},
		{"knows K1, a check of k2 started a fetch and its caller gave up", []tokentest.Key{tokentest.K1}, 2 * time.Minute, []tokentest.Key{tokentest.K1, tokentest.K2}, k2Token, "valid", 1, k2Token},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: the verifier in the state of the case; the source counts its calls from now on
			clock := tokentest.NewClock()
			clock.Advance(-tc.since)
			src := &abortingSource{Source: tokentest.NewSource(tc.initialKeys...)}
			src.SetFailing(tc.initialKeys == nil)
			v := tokencheck.NewVerifier(src, tokencheck.Config{Issuer: tokentest.Issuer, Now: clock.Now})
			_ = v.LoadKeys(context.Background())
			clock.Set(tokentest.Now)
			src.SetKeys(tc.sourceKeys...)
			src.SetFailing(tc.sourceKeys == nil)
			src.ResetCalls()
			if tc.abortedBy != "" {
				checkAndGiveUp(v, src, tc.abortedBy)
			}

			// when
			_, err := v.Verify(context.Background(), tc.token)

			// then
			switch tc.want {
			case "valid":
				if err != nil {
					t.Errorf("want valid, got %v", err)
				}
			case "nokeys":
				if !errors.Is(err, tokencheck.ErrNoKeys) {
					t.Errorf("want no keys, got %v", err)
				}
			default:
				if !errors.Is(err, tokencheck.ErrInvalid) {
					t.Errorf("want invalid, got %v", err)
				}
			}
			if src.Calls() != tc.fetches {
				t.Errorf("fetches: got %d, want %d", src.Calls(), tc.fetches)
			}
		})
	}
}

// abortingSource is the key source of TestVerifyFetchesKeysAgain. Once armed, its next fetch waits until the caller
// that started it has given up, and then delivers only if the context of the fetch itself still lives.
type abortingSource struct {
	*tokentest.Source
	mu         sync.Mutex
	callerGone <-chan struct{}
	started    chan struct{}
}

// arm makes the next fetch wait for callerGone.
func (s *abortingSource) arm(callerGone <-chan struct{}) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.callerGone, s.started = callerGone, make(chan struct{})
}

func (s *abortingSource) FetchKeys(ctx context.Context) (map[string]ed25519.PublicKey, error) {
	s.mu.Lock()
	callerGone, started := s.callerGone, s.started
	s.callerGone = nil
	s.mu.Unlock()
	keys, err := s.Source.FetchKeys(ctx)
	if callerGone == nil {
		return keys, err
	}
	close(started)
	<-callerGone
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return keys, err
}

// checkAndGiveUp checks the token with a caller that gives up while the fetch it started runs, and waits until that
// check has returned.
func checkAndGiveUp(v *tokencheck.Verifier, src *abortingSource, token string) {
	ctx, giveUp := context.WithCancel(context.Background())
	src.arm(ctx.Done())
	done := make(chan struct{})
	go func() {
		_, _ = v.Verify(ctx, token)
		close(done)
	}()
	<-src.started
	giveUp()
	<-done
}
