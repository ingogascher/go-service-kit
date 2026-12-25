package gateway

import (
	"net/http"
	"strings"
	"time"
)

// CookieName is the name of the token cookie: it carries the access token between browser and gateway. No service
// reads, sets or gets it; behind the gateway the token is a bearer token.
const CookieName = "access_token"

// Cookies sets and clears the token cookie in the header of an answer — the one place that knows its attributes: Path /,
// HttpOnly, SameSite=Lax, Secure on https (Secure follows the project address: a dev stack on http://localhost would
// otherwise lose the cookie). It lasts until the token's expiry plus the idle timeout, so the gateway can still renew an
// expired token.
type Cookies struct {
	Secure      bool
	IdleTimeout time.Duration
	// Now is the clock (default time.Now).
	Now func() time.Time
}

// Set puts the token into the cookie; expiresAt is the token's expiry.
func (c Cookies) Set(h http.Header, token string, expiresAt time.Time) {
	now := time.Now
	if c.Now != nil {
		now = c.Now
	}
	end := expiresAt.Add(c.IdleTimeout)
	cookie := http.Cookie{ //nolint:gosec // G124: HttpOnly and SameSite are set; Secure follows the project address (https)
		Name: CookieName, Value: token, Path: "/", Expires: end, MaxAge: int(end.Sub(now()).Seconds()),
		HttpOnly: true, Secure: c.Secure, SameSite: http.SameSiteLaxMode,
	}
	h.Add("Set-Cookie", cookie.String())
}

// Clear deletes the cookie (same attributes, Max-Age -1).
func (c Cookies) Clear(h http.Header) {
	cookie := http.Cookie{ //nolint:gosec // G124: as in Set
		Name: CookieName, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, Secure: c.Secure, SameSite: http.SameSiteLaxMode,
	}
	h.Add("Set-Cookie", cookie.String())
}

// tokenOfCookie is the token in the token cookie of the request, "" if none.
func tokenOfCookie(r *http.Request) string {
	c, err := r.Cookie(CookieName)
	if err != nil {
		return ""
	}
	return c.Value
}

// dropTokenCookie removes the token cookie from the request; the other cookies stay as the client sent them.
func dropTokenCookie(h http.Header) {
	var kept []string
	for _, line := range h.Values("Cookie") {
		for pair := range strings.SplitSeq(line, ";") {
			pair = strings.TrimSpace(pair)
			if name, _, _ := strings.Cut(pair, "="); pair != "" && strings.TrimSpace(name) != CookieName {
				kept = append(kept, pair)
			}
		}
	}
	h.Del("Cookie")
	if len(kept) > 0 {
		h.Set("Cookie", strings.Join(kept, "; "))
	}
}
