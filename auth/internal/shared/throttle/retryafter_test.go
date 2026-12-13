package throttle_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/ingogascher/go-service-kit/tokencheck/tokentest"

	"github.com/ingogascher/go-service-kit/auth/internal/shared/throttle"
)

// t0 is the start of the failures of the cases.
var t0 = tokentest.Now

// failuresAt counts n failures of the name from A, the i-th at start + i·step.
func failuresAt(l *throttle.Limiter, clock *tokentest.Clock, name string, n int, start time.Time, step time.Duration) {
	for i := range n {
		clock.Set(start.Add(time.Duration(i) * step))
		l.Failure(name, addressA)
	}
}

// othersAt counts n failures from A at the time, each for a name of its own.
func othersAt(l *throttle.Limiter, clock *tokentest.Clock, n int, at time.Time) {
	clock.Set(at)
	for i := range n {
		l.Failure(fmt.Sprintf("anderer%02d", i), addressA)
	}
}

// 015 TC-009 — the login brake tells the seconds until it lets anna from A sign in again (S-020, S-021).
func TestTC015_009_EndOfTheLockOfTheLoginBrake(t *testing.T) {
	cases := []struct {
		name     string
		failures func(l *throttle.Limiter, clock *tokentest.Clock)
		at       time.Time
		want     int
	}{
		{"5× anna from A one minute apart from t0", func(l *throttle.Limiter, c *tokentest.Clock) {
			failuresAt(l, c, "anna", 5, t0, time.Minute)
		}, t0.Add(5 * time.Minute), 600},
		{"5× anna from A from t0 + 0.4 s one minute apart (rounded up)", func(l *throttle.Limiter, c *tokentest.Clock) {
			failuresAt(l, c, "anna", 5, t0.Add(400*time.Millisecond), time.Minute)
		}, t0.Add(5 * time.Minute), 601},
		{"5× anna from A at t0 (at least 1)", func(l *throttle.Limiter, c *tokentest.Clock) {
			failuresAt(l, c, "anna", 5, t0, 0)
		}, t0.Add(15*time.Minute - 200*time.Millisecond), 1},
		{"15× others at t0, 5× anna at t0 + 5 min (both locks)", func(l *throttle.Limiter, c *tokentest.Clock) {
			othersAt(l, c, 15, t0)
			failuresAt(l, c, "anna", 5, t0.Add(5*time.Minute), 0)
		}, t0.Add(6 * time.Minute), 840},
		{"20× others at t0 (only the lock of the address)", func(l *throttle.Limiter, c *tokentest.Clock) {
			othersAt(l, c, 20, t0)
		}, t0.Add(time.Minute), 840},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: the brake with the default limits and a set clock; the failures of the case
			clock := tokentest.NewClock()
			l := throttle.New(throttle.Limits{PerName: 5, PerAddress: 20, Window: 15 * time.Minute}, clock.Now)
			tc.failures(l, clock)
			clock.Set(tc.at)

			// when
			got := l.RetryAfter("anna", addressA)

			// then
			if got != tc.want {
				t.Fatalf("wait %d s, want %d s", got, tc.want)
			}
			clock.Set(tc.at.Add(time.Duration(got)*time.Second - time.Second))
			if l.Allowed("anna", addressA) {
				t.Errorf("login one second before the end of the wait allowed")
			}
			clock.Set(tc.at.Add(time.Duration(got) * time.Second))
			if !l.Allowed("anna", addressA) {
				t.Errorf("login after the wait refused")
			}
		})
	}
}
