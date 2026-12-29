package integration

import (
	"net/http"
	"testing"
	"time"

	"github.com/ingogascher/go-service-kit/auth/internal/shared/users"
	"github.com/ingogascher/go-service-kit/auth/tests/support"
	"github.com/ingogascher/go-service-kit/database/databasetest"
	"github.com/ingogascher/go-service-kit/tokencheck/tokentest"
)

// 072 TC-001 — a query that waits for a lock ends after three seconds; the auth service answers 503 (S-001, S-003).
func TestTC072_001_LockHoldsUpTheDeletionOfAnAccount(t *testing.T) {
	databasetest.OnlyPostgres(t, "SQLite kennt keine Zeilensperre")
	// given: another transaction holds anna's row, for six seconds at most
	a := support.Start(t)
	token := adminToken(t, a)
	other := a.DB.Begin()
	t.Cleanup(func() { other.Rollback() })
	if _, _, err := users.NewUserRepository(other).LockByID(t.Context(), tokentest.Anna.ID); err != nil {
		t.Fatalf("given: lock: %v", err)
	}
	release := time.AfterFunc(6*time.Second, func() { other.Rollback() })
	t.Cleanup(func() { release.Stop() })

	// when
	start := time.Now()
	w := a.Do(http.MethodDelete, "/auth/users/"+tokentest.Anna.ID, nil, token, "")
	took := time.Since(start)

	// then
	if w.Code != http.StatusServiceUnavailable {
		t.Errorf("status %d, want 503", w.Code)
	}
	if took < 3*time.Second || took >= 5*time.Second {
		t.Errorf("answer after %s, want 3 to 5 seconds", took)
	}
	if _, there := listUsers(t, a)[tokentest.Anna.ID]; !there {
		t.Error("the account is gone")
	}
}
