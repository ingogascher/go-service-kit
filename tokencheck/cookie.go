package tokencheck

import (
	"net/http"
	"time"
)

// Cookies sets and clears the token cookie of an answer — the one place that knows its attributes: Path /, HttpOnly,
// SameSite=Lax, Secure on https (Secure follows the project address: a dev stack on http://localhost would otherwise
// lose the cookie). It lasts until the token's expiry plus the idle timeout, so the gateway can still renew an expired
// token.
type Cookies struct {
	Secure      bool
	IdleTimeout time.Duration
	// Now is the clock (default time.Now).
	Now func() time.Time
}

// Set puts the token into the cookie; expiresAt is the token's expiry.
func (c Cookies) Set(w http.ResponseWriter, token string, expiresAt time.Time) {
	now := time.Now
	if c.Now != nil {
		now = c.Now
	}
	end := expiresAt.Add(c.IdleTimeout)
	http.SetCookie(w, &http.Cookie{ //nolint:gosec // G124: HttpOnly and SameSite are set; Secure follows the project address (https)
		Name: CookieName, Value: token, Path: "/", Expires: end, MaxAge: int(end.Sub(now()).Seconds()),
		HttpOnly: true, Secure: c.Secure, SameSite: http.SameSiteLaxMode,
	})
}

// Clear deletes the cookie (same attributes, Max-Age -1).
func (c Cookies) Clear(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{ //nolint:gosec // G124: as in Set
		Name: CookieName, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, Secure: c.Secure, SameSite: http.SameSiteLaxMode,
	})
}

// AddCookie puts the token into the token cookie of an outgoing request.
func AddCookie(r *http.Request, token string) {
	r.AddCookie(&http.Cookie{Name: CookieName, Value: token}) //nolint:gosec // G124: a request cookie carries no attributes
}
