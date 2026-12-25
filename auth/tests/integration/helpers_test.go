package integration

import (
	"context"
	"testing"
	"time"

	"github.com/ingogascher/go-service-kit/tokencheck/tokentest"

	"github.com/ingogascher/go-service-kit/auth/tests/support"
)

// adminToken is the token of the first admin in an open session (opened here).
func adminToken(t *testing.T, a *support.App) string {
	t.Helper()
	support.OpenSession(t, a.Pool, tokentest.Admin.ID, tokentest.AdminSession, time.Now().Add(-time.Hour))
	return support.Token(tokentest.Admin, tokentest.AdminSession, 0)
}

// userCount counts the users in the database.
func userCount(t *testing.T, a *support.App) int {
	t.Helper()
	var n int
	if err := a.Pool.QueryRow(context.Background(), "SELECT count(*) FROM users").Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}
