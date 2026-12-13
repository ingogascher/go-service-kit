package messaging_test

import (
	"testing"
	"time"

	"github.com/ingogascher/go-service-kit/messaging"
)

// TC-016 — the retry plan: growing waits, at least five minutes between the first and the fifth attempt (S-012,
// S-030).
func TestTC008_016_RetryPlan(t *testing.T) {
	// given: the retry plan of the package with its defaults
	plan := messaging.DefaultRetryPlan()

	// when: the waits before the second to fifth attempt
	var waits []time.Duration
	for attempt := 2; attempt <= 5; attempt++ {
		waits = append(waits, plan.Delay(attempt))
	}

	// then: each is longer than the one before; together at least five minutes
	var sum time.Duration
	for i, w := range waits {
		if i > 0 && w <= waits[i-1] {
			t.Errorf("wait before attempt %d (%v) is not longer than before attempt %d (%v)", i+2, w, i+1, waits[i-1])
		}
		sum += w
	}
	if sum < 5*time.Minute {
		t.Errorf("waits %v add up to %v, want at least 5 min", waits, sum)
	}
}
