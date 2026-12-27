package throttle_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ingogascher/go-service-kit/tokencheck/tokentest"

	"github.com/ingogascher/go-service-kit/auth/internal/features/login"
	"github.com/ingogascher/go-service-kit/auth/internal/shared/passwords"
	"github.com/ingogascher/go-service-kit/auth/internal/shared/throttle"
	"github.com/ingogascher/go-service-kit/auth/internal/shared/users"
)

// addressA is the client address A of the cases.
const addressA = "192.0.2.10"

// defaultBrake is the login brake with the default limits: 5 per name and address, 20 per address, 15 min.
func defaultBrake() *throttle.Limiter {
	return throttle.New(throttle.Limits{PerName: 5, PerAddress: 20, Window: 15 * time.Minute}, tokentest.NewClock().Now)
}

// lockAddressA counts 20 failures from A, each for a name of its own: A is locked.
func lockAddressA(l *throttle.Limiter) {
	for i := range 20 {
		l.Failure(fmt.Sprintf("fehlversuch%02d", i), addressA)
	}
}

// The login brake keeps entries only for failed attempts.
func TestLoginBrakeKeepsOnlyFailures(t *testing.T) {
	const asBefore = -1
	cases := []struct {
		name   string
		locked bool
		logins func(l *throttle.Limiter)
		want   int // entries afterwards; asBefore: as many as before the logins
	}{
		{"address locked after 20 failures, 1000 checks with unique names", true, func(l *throttle.Limiter) {
			for i := range 1000 {
				l.Allowed(fmt.Sprintf("login%04d", i), addressA)
			}
		}, asBefore},
		{"empty, 1 successful login", false, func(l *throttle.Limiter) {
			l.Allowed("anna", addressA)
			l.Success("anna", addressA)
		}, 0},
		{"empty, 1 failure for anna", false, func(l *throttle.Limiter) {
			l.Allowed("anna", addressA)
			l.Failure("anna", addressA)
		}, 2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: the brake with the default limits and the situation of the case
			l := defaultBrake()
			if tc.locked {
				lockAddressA(l)
			}
			before := l.Size()

			// when
			tc.logins(l)

			// then
			want := tc.want
			if want == asBefore {
				want = before
			}
			if got := l.Size(); got != want {
				t.Fatalf("%d entries, want %d", got, want)
			}
		})
	}
}

// noUsers is a user store without users: every name is unknown.
type noUsers struct{}

func (noUsers) ByName(context.Context, string) (users.User, error) {
	return users.User{}, users.ErrNotFound
}

func (noUsers) OpenSession(context.Context, string, string) (string, error) {
	return "", errors.New("no sessions")
}

// Logins from a locked address go through the login handler and leave no entry in the brake.
func TestLockedLoginsLeaveNoEntries(t *testing.T) {
	// given: the login handler with the real brake (default limits), A locked after 20 failures; E entries
	brake := defaultBrake()
	lockAddressA(brake)
	handler := &login.Handler{
		Users: noUsers{}, Hasher: passwords.NewArgon2id(), Brake: brake,
		Logger: slog.New(slog.NewJSONHandler(io.Discard, nil)), Slots: make(chan struct{}, 4),
	}
	before := brake.Size()

	// when: 1000 logins from A, each with a name of its own
	for i := range 1000 {
		r := httptest.NewRequest(http.MethodPost, "/auth/login",
			strings.NewReader(fmt.Sprintf(`{"name":"login%04d","password":"beliebig-beliebig"}`, i)))
		r.RemoteAddr = addressA + ":50000"
		handler.ServeHTTP(httptest.NewRecorder(), r)
	}

	// then
	if got := brake.Size(); got != before {
		t.Fatalf("%d entries, want %d (as before)", got, before)
	}
}
