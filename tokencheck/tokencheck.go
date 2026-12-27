// Package tokencheck verifies the access tokens of the auth service (EdDSA, key ID, issuer, claims, expiry) with the
// public keys from a key source (JWKS), takes them from requests only as bearer token (the token cookie ends at the
// gateway), and authorizes requests by role. The gateway, the auth service and every Go
// service use it; the identity comes only from the verified token (ADR "Gateway authenticates, services authorize").
package tokencheck

import (
	"context"
	"crypto/ed25519"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/ingogascher/go-service-kit/jsonhttp"
)

// Role is one of the predefined roles.
type Role string

// The predefined roles.
const (
	RoleAdmin Role = "admin"
	RoleUser  Role = "user"
	RoleGuest Role = "guest"
)

// AllRoles lists every predefined role.
var AllRoles = []Role{RoleAdmin, RoleUser, RoleGuest}

// ParseRole returns the role named s, false if it is not predefined.
func ParseRole(s string) (Role, bool) {
	for _, r := range AllRoles {
		if string(r) == s {
			return r, true
		}
	}
	return "", false
}

// Identity is who a verified token belongs to.
type Identity struct {
	UserID    string
	Name      string
	Role      Role
	SessionID string
	ExpiresAt time.Time
	// MustChangePassword: the person has not changed the start password yet. The gateway refuses such a request before
	// it reaches a service; a token without the claim says no.
	MustChangePassword bool
	// Claims are the own claims of the project in the token (every claim but the fixed ones), by name.
	Claims map[string]any
}

// Errors of Verify and VerifyRequest.
var (
	ErrNoToken = errors.New("tokencheck: no token")
	ErrInvalid = errors.New("tokencheck: invalid token")
	ErrExpired = errors.New("tokencheck: token expired")
	ErrNoKeys  = errors.New("tokencheck: no public key known")
)

// KeySource delivers the public keys by key ID.
type KeySource interface {
	FetchKeys(ctx context.Context) (map[string]ed25519.PublicKey, error)
}

// Config of a Verifier; zero durations mean the defaults.
type Config struct {
	Issuer string
	// Roles is the role set of the project (nil: AllRoles); a token of another role is invalid.
	Roles []Role
	// RefreshInterval: keys are fetched again at the latest after this (default 5 min).
	RefreshInterval time.Duration
	// UnknownKeyInterval: at most one fetch per interval because of an unknown key ID (default 1 min).
	UnknownKeyInterval time.Duration
	// NoKeysInterval: at most one fetch per interval while no key is known (default 1 s).
	NoKeysInterval time.Duration
	// Now is the clock (default time.Now).
	Now func() time.Time
}

// Verifier checks tokens against the keys of its source.
type Verifier struct {
	src    KeySource
	cfg    Config
	parser *jwt.Parser

	mu          sync.Mutex
	keys        map[string]ed25519.PublicKey
	lastAttempt time.Time
}

// NewVerifier returns a verifier that has not fetched any key yet.
func NewVerifier(src KeySource, cfg Config) *Verifier {
	if cfg.RefreshInterval <= 0 {
		cfg.RefreshInterval = 5 * time.Minute
	}
	if cfg.UnknownKeyInterval <= 0 {
		cfg.UnknownKeyInterval = time.Minute
	}
	if cfg.NoKeysInterval <= 0 {
		cfg.NoKeysInterval = time.Second
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	parser := jwt.NewParser(
		jwt.WithValidMethods([]string{jwt.SigningMethodEdDSA.Alg()}),
		jwt.WithIssuer(cfg.Issuer),
		jwt.WithExpirationRequired(),
		jwt.WithTimeFunc(cfg.Now),
	)
	return &Verifier{src: src, cfg: cfg, parser: parser}
}

// LoadKeys fetches the keys now (e.g. at start).
func (v *Verifier) LoadKeys(ctx context.Context) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.fetchLocked(ctx)
}

// fetchTimeout bounds one fetch of the keys. The fetch runs detached from the caller that triggered it (a caller
// that gives up must not cost the next fetch, see Config), and the mutex is held while it runs.
const fetchTimeout = 5 * time.Second

// fetchLocked fetches the keys; on failure the known keys stay.
func (v *Verifier) fetchLocked(ctx context.Context) error {
	v.lastAttempt = v.cfg.Now()
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), fetchTimeout)
	defer cancel()
	keys, err := v.src.FetchKeys(ctx)
	if err != nil {
		return err
	}
	v.keys = keys
	return nil
}

// sinceAttempt is the time since the last fetch; a verifier that never fetched is due at once.
func (v *Verifier) sinceAttempt() time.Duration {
	if v.lastAttempt.IsZero() {
		return time.Duration(1<<63 - 1)
	}
	return v.cfg.Now().Sub(v.lastAttempt)
}

// key returns the key of the ID, fetching the set again when it is due (see Config).
func (v *Verifier) key(ctx context.Context, kid string) (ed25519.PublicKey, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	switch {
	case len(v.keys) == 0 && v.sinceAttempt() >= v.cfg.NoKeysInterval:
		_ = v.fetchLocked(ctx)
	case len(v.keys) > 0 && v.sinceAttempt() >= v.cfg.RefreshInterval:
		_ = v.fetchLocked(ctx)
	}
	if len(v.keys) == 0 {
		return nil, ErrNoKeys
	}
	if k, ok := v.keys[kid]; ok {
		return k, nil
	}
	if v.sinceAttempt() >= v.cfg.UnknownKeyInterval {
		_ = v.fetchLocked(ctx)
		if k, ok := v.keys[kid]; ok {
			return k, nil
		}
	}
	return nil, ErrInvalid
}

// claims are the claims of an access token.
type claims struct {
	jwt.RegisteredClaims
	SessionID string `json:"sid"`
	Name      string `json:"name"`
	Role      string `json:"role"`
	// MustChangePassword is in the token only while it is true.
	MustChangePassword bool `json:"must_change_password"`
}

var canonicalUUID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// Verify checks a token. An expired but otherwise valid token returns its identity together with ErrExpired.
func (v *Verifier) Verify(ctx context.Context, raw string) (Identity, error) {
	var c claims
	var keyErr error
	_, err := v.parser.ParseWithClaims(raw, &c, func(t *jwt.Token) (any, error) {
		kid, _ := t.Header["kid"].(string)
		if kid == "" {
			keyErr = ErrInvalid
			return nil, keyErr
		}
		k, err := v.key(ctx, kid)
		keyErr = err
		return k, err
	})
	if errors.Is(keyErr, ErrNoKeys) {
		return Identity{}, ErrNoKeys
	}
	expired := errors.Is(err, jwt.ErrTokenExpired) && onlyExpired(err)
	if err != nil && !expired {
		return Identity{}, ErrInvalid
	}
	id, ok := identityOf(c, v.cfg.RoleSet())
	if !ok {
		return Identity{}, ErrInvalid
	}
	id.Claims = ownClaims(raw)
	if expired {
		return id, ErrExpired
	}
	return id, nil
}

// onlyExpired tells whether expiry is the only problem of a token: the parser checks the signature before the claims
// and joins every failed claim check into one error.
func onlyExpired(err error) bool {
	return !errors.Is(err, jwt.ErrTokenInvalidIssuer) && !errors.Is(err, jwt.ErrTokenRequiredClaimMissing) &&
		!errors.Is(err, jwt.ErrTokenNotValidYet) && !errors.Is(err, jwt.ErrTokenUsedBeforeIssued)
}

func identityOf(c claims, set []Role) (Identity, bool) {
	role := Role(c.Role)
	if !hasRole(role, set) || !canonicalUUID.MatchString(c.Subject) || c.Name == "" || c.SessionID == "" || c.ExpiresAt == nil {
		return Identity{}, false
	}
	return Identity{UserID: c.Subject, Name: c.Name, Role: role, SessionID: c.SessionID, ExpiresAt: c.ExpiresAt.Time,
		MustChangePassword: c.MustChangePassword}, true
}

// TokenFromRequest takes the token from the Authorization header (Bearer); a cookie never counts. A header of another
// form: ErrInvalid; none: ErrNoToken.
func TokenFromRequest(r *http.Request) (string, error) {
	h := r.Header.Get("Authorization")
	if h == "" {
		return "", ErrNoToken
	}
	scheme, token, _ := strings.Cut(h, " ")
	token = strings.TrimSpace(token)
	if !strings.EqualFold(scheme, "Bearer") || token == "" {
		return "", ErrInvalid
	}
	return token, nil
}

// SetBearer puts the token into the Authorization header (Bearer) of a request to a service, replacing the one it has.
func SetBearer(r *http.Request, token string) {
	r.Header.Set("Authorization", "Bearer "+token)
}

// VerifyRequest verifies the token of the request (TokenFromRequest, then Verify).
func (v *Verifier) VerifyRequest(r *http.Request) (Identity, error) {
	raw, err := TokenFromRequest(r)
	if err != nil {
		return Identity{}, err
	}
	return v.Verify(r.Context(), raw)
}

type identityKey struct{}

// RequireRoles lets a request through only with a valid, unexpired token of one of the roles: 401 without, 403 for
// another role, 503 while no key is known. The handler reads the identity with IdentityFrom.
func RequireRoles(v *Verifier, roles ...Role) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			id, err := v.VerifyRequest(r)
			switch {
			case errors.Is(err, ErrNoKeys):
				jsonhttp.Error(w, http.StatusServiceUnavailable, "keys_unavailable")
				return
			case err != nil:
				jsonhttp.Error(w, http.StatusUnauthorized, "unauthorized")
				return
			}
			if !hasRole(id.Role, roles) {
				jsonhttp.Error(w, http.StatusForbidden, "forbidden")
				return
			}
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), identityKey{}, id)))
		})
	}
}

// Route is an entry of the route table of a service: a ServeMux pattern ("POST /auth/login"), whether it is public
// (reachable without a token, served without a token check) or the roles allowed, and the handler. Every route is
// public or names roles. The table is the one place of the routes and their roles; the overview of the service reads
// it from the source (package overview), so keep it a literal []tokencheck.Route.
type Route struct {
	Pattern string
	Public  bool
	Roles   []Role
	Handler http.Handler
}

// Register registers the routes on mux — the router of the module (jsonhttp.NewServeMux), which answers unnormalized
// paths with 404 instead of a redirect — each with roles behind RequireRoles(v, roles...), a public one without. A role
// set of the verifier that is not valid (CheckRoles) or a route table that is open or contradictory is an error naming
// the role or the route: the service does not start.
func Register(mux *jsonhttp.ServeMux, v *Verifier, routes []Route) error {
	if err := CheckRoles(v.cfg.Roles); err != nil {
		return err
	}
	if err := checkTable(routes, v.cfg.RoleSet()); err != nil {
		return err
	}
	for _, route := range routes {
		handler := route.Handler
		if !route.Public {
			handler = RequireRoles(v, route.Roles...)(handler)
		}
		mux.Handle(route.Pattern, handler)
	}
	return nil
}

func hasRole(role Role, roles []Role) bool {
	for _, r := range roles {
		if r == role {
			return true
		}
	}
	return false
}

// IdentityFrom returns the identity RequireRoles put into the context.
func IdentityFrom(ctx context.Context) (Identity, bool) {
	id, ok := ctx.Value(identityKey{}).(Identity)
	return id, ok
}
