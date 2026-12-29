package integration

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/ingogascher/go-service-kit/auth/internal/shared/users"
	"github.com/ingogascher/go-service-kit/auth/tests/support"
	"github.com/ingogascher/go-service-kit/tokencheck/tokentest"
)

// adminToken is the token of the first admin in an open session (opened here).
func adminToken(t *testing.T, a *support.App) string {
	t.Helper()
	support.OpenSession(t, a.DB, tokentest.Admin.ID, tokentest.AdminSession, time.Now().Add(-time.Hour))
	return support.Token(tokentest.Admin, tokentest.AdminSession, 0)
}

// userCount counts the users in the database.
func userCount(t *testing.T, a *support.App) int {
	t.Helper()
	n, err := users.NewUserRepository(a.DB.DB).Count(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// userByID is the stored user.
func userByID(t *testing.T, a *support.App, id string) users.User {
	t.Helper()
	u, ok, err := users.NewUserRepository(a.DB.DB).ByKey(context.Background(), id)
	if err != nil || !ok {
		t.Fatalf("user %s: stored %t (%v)", id, ok, err)
	}
	return u
}

// sessionsOf are the sessions of the user.
func sessionsOf(t *testing.T, a *support.App, userID string) []users.Session {
	t.Helper()
	all, err := users.NewSessionRepository(a.DB.DB).All(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return slices.DeleteFunc(all, func(s users.Session) bool { return s.UserID != userID })
}
