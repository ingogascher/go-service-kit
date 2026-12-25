package integration

import (
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ingogascher/go-service-kit/tokencheck/tokentest"

	"github.com/ingogascher/go-service-kit/auth/internal/shared/passwords"
	"github.com/ingogascher/go-service-kit/auth/tests/support"
)

// Login: a session and the user, regardless of case; every failure gives the same answer. The token of the answer:
// 056 TC-003 (ersetzt 006 TC-025).
func TestLogin(t *testing.T) {
	cases := []struct {
		name, user, secret string
		wantStatus         int
		wantUser           *tokentest.User
	}{
		{"anna, right password", "anna", tokentest.Anna.Secret, http.StatusOK, &tokentest.Anna},
		{"Anna in other case", "Anna", tokentest.Anna.Secret, http.StatusOK, &tokentest.Anna},
		{"unknown name zorro", "zorro", "zorro-geheim-2026", http.StatusUnauthorized, nil},
		{"bernd deactivated", "bernd", tokentest.Bernd.Secret, http.StatusUnauthorized, nil},
		{"anna, wrong password", "anna", "falsch-falsch-falsch", http.StatusUnauthorized, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: the standard users
			a := support.Start(t)
			zorro := a.Login("zorro", "zorro-geheim-2026", "198.51.100.99")

			// when
			w := a.Login(tc.user, tc.secret, "")

			// then
			if w.Code != tc.wantStatus {
				t.Fatalf("status %d, want %d", w.Code, tc.wantStatus)
			}
			if tc.wantUser == nil {
				if w.Body.String() != zorro.Body.String() || zorro.Code != http.StatusUnauthorized {
					t.Fatalf("answer %q differs from the one for zorro %q", w.Body.String(), zorro.Body.String())
				}
				return
			}
			body := support.Body(t, w)
			if body["user_id"] != tc.wantUser.ID || body["name"] != tc.wantUser.Name || body["role"] != tc.wantUser.Role {
				t.Fatalf("body %v", body)
			}
		})
	}
}

func median(ds []time.Duration) time.Duration {
	sort.Slice(ds, func(i, j int) bool { return ds[i] < ds[j] })
	return ds[len(ds)/2]
}

// The response time does not tell whether a name exists.
func TestLoginTimeDoesNotRevealNames(t *testing.T) {
	// given: the standard users hashed with the service's parameters; the brake set so high it does not bite
	a := support.Start(t, support.WithEnv("AUTH_LOGIN_MAX_FAILURES_PER_NAME", "1000"),
		support.WithEnv("AUTH_LOGIN_MAX_FAILURES_PER_ADDRESS", "1000"))
	var unknown, wrong []time.Duration

	// when: 15 logins each with an unknown name and with anna and a wrong password, alternating
	for range 15 {
		start := time.Now()
		a.Login("zorro", "falsch-falsch-falsch", "")
		unknown = append(unknown, time.Since(start))
		start = time.Now()
		a.Login("anna", "falsch-falsch-falsch", "")
		wrong = append(wrong, time.Since(start))
	}

	// then
	mu, mw := median(unknown), median(wrong)
	if diff := mu - mw; diff > mw/5 || -diff > mw/5 {
		t.Fatalf("medians differ by more than 20 %%: unknown %v, wrong password %v", mu, mw)
	}
}

// heldHasher holds the first password check until it is released.
type heldHasher struct {
	passwords.Hasher
	once    sync.Once
	entered chan struct{}
	release chan struct{}
}

func (h *heldHasher) Verify(password, encoded string) (bool, error) {
	h.once.Do(func() {
		close(h.entered)
		<-h.release
	})
	return h.Hasher.Verify(password, encoded)
}

// Over the limit of concurrent logins a login gets 503 and the service keeps answering.
func TestConcurrentLoginsOverTheLimit(t *testing.T) {
	// given: limit 1; the first login of anna is held in the password check
	h := &heldHasher{Hasher: passwords.NewArgon2id(), entered: make(chan struct{}), release: make(chan struct{})}
	a := support.Start(t, support.WithEnv("AUTH_LOGIN_MAX_CONCURRENT", "1"), support.WithHasher(h))
	first := make(chan *httptest.ResponseRecorder)
	go func() { first <- a.Login("anna", tokentest.Anna.Secret, "") }()
	<-h.entered

	// when: a second login and a fetch of the public keys, then the first is released
	second := a.Login("anna", tokentest.Anna.Secret, "")
	keys := a.Do(http.MethodGet, "/.well-known/jwks.json", nil, "", "")
	close(h.release)
	firstDone := <-first

	// then
	if second.Code != http.StatusServiceUnavailable {
		t.Errorf("second login %d, want 503", second.Code)
	}
	if keys.Code != http.StatusOK {
		t.Errorf("public keys %d, want 200", keys.Code)
	}
	if firstDone.Code != http.StatusOK {
		t.Errorf("first login %d, want 200", firstDone.Code)
	}
}

// A login with a name against the rule for user names gets the answer of an unknown name and leaves nothing in the
// login brake.
func TestLoginWithNameAgainstTheRule(t *testing.T) {
	cases := []struct {
		name, user string
	}{
		{"NUL in the name", "qa\u0000x"},
		{"15,000 characters", strings.Repeat("a", 15_000)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: the standard users; the brake locks an address after its first failure (so an entry would show);
			// the answer for the unknown name zorro from another address
			a := support.Start(t, support.WithEnv("AUTH_LOGIN_MAX_FAILURES_PER_ADDRESS", "1"))
			zorro := a.Login("zorro", "zorro-geheim-2026", "198.51.100.99")

			// when
			w := a.Login(tc.user, "beliebig-beliebig", "")

			// then
			if w.Code != http.StatusUnauthorized || w.Code != zorro.Code || w.Body.String() != zorro.Body.String() {
				t.Fatalf("answer %d %q, want the one for zorro %d %q", w.Code, w.Body.String(), zorro.Code, zorro.Body.String())
			}
			if got := a.Login("anna", tokentest.Anna.Secret, "").Code; got != http.StatusOK {
				t.Fatalf("anna from the same address afterwards %d, want 200 (no entry in the brake)", got)
			}
		})
	}
}
