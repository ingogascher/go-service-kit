package integration

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/ingogascher/go-service-kit/tokencheck/tokentest"

	"github.com/ingogascher/go-service-kit/auth/tests/support"
)

// idle is the default idle timeout.
const idle = 60 * time.Minute

// adminToken is the token of the first admin in an open session (opened here).
func adminToken(t *testing.T, a *support.App) string {
	t.Helper()
	support.OpenSession(t, a.Pool, tokentest.Admin.ID, tokentest.AdminSession, time.Now().Add(-time.Hour))
	return support.Token(tokentest.Admin, tokentest.AdminSession, 0)
}

// checkTokenCookie checks the cookie that carries a new token: HttpOnly, SameSite=Lax, Secure as wanted, and it lasts
// at least until the token's exp plus the idle timeout.
func checkTokenCookie(t *testing.T, w *httptest.ResponseRecorder, wantSecure bool) string {
	t.Helper()
	c := support.TokenCookie(w)
	if c == nil || c.Value == "" {
		t.Fatal("no token cookie")
	}
	if !c.HttpOnly || c.SameSite != http.SameSiteLaxMode || c.Secure != wantSecure {
		t.Fatalf("cookie HttpOnly=%v SameSite=%v Secure=%v", c.HttpOnly, c.SameSite, c.Secure)
	}
	exp, ok := support.Claims(t, c.Value)["exp"].(float64)
	if !ok {
		t.Fatal("token without exp")
	}
	minEnd := time.Unix(int64(exp), 0).Add(idle)
	byMaxAge := time.Now().Add(time.Duration(c.MaxAge)*time.Second + 5*time.Second)
	if c.Expires.Before(minEnd) && byMaxAge.Before(minEnd) {
		t.Fatalf("cookie ends %v (max-age %d), want at least %v", c.Expires, c.MaxAge, minEnd)
	}
	return c.Value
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
