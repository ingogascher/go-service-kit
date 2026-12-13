// Package tokentest holds the standard test data of the token check: three Ed25519 key pairs (K1, K2, KX), the
// standard users, a builder for tokens, a key source with a call counter and a clock that only moves when told.
// Test support only: production code never imports it. It does not import tokencheck, so it can be copied along.
package tokentest

import (
	"context"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"sync"
	"time"
)

// Now is the fixed "now" of every unit test.
var Now = time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)

// Issuer is the issuer the standard token carries and the services are configured with.
const Issuer = "auth-service"

// TokenTTL is the default lifetime of an access token.
const TokenTTL = 30 * time.Minute

// Key is an Ed25519 key pair with its key ID.
type Key struct {
	ID      string
	Private ed25519.PrivateKey
	Public  ed25519.PublicKey
}

func newKey(id string) Key {
	seed := sha256.Sum256([]byte("tokentest-key-" + id))
	private := ed25519.NewKeyFromSeed(seed[:])
	return Key{ID: id, Private: private, Public: private.Public().(ed25519.PublicKey)}
}

// The three test keys: K1 is the current key of the auth service, K2 a second known one, KX is known to nobody.
var (
	K1 = newKey("k1")
	K2 = newKey("k2")
	KX = newKey("kx")
)

// PKCS8Base64 is the private key as the project environment carries it (PKCS #8, DER, base64).
func (k Key) PKCS8Base64() string {
	der, err := x509.MarshalPKCS8PrivateKey(k.Private)
	if err != nil {
		panic(err)
	}
	return base64.StdEncoding.EncodeToString(der)
}

// User is a standard user of the auth service.
type User struct {
	ID     string
	Name   string
	Role   string
	Secret string // the user's valid, known password
	Active bool
}

// The standard users: admin (the only active admin), anna (user), gast (guest), bernd (user, deactivated).
var (
	Admin = User{ID: "0b7e6c1a-4f2d-4c8e-9a51-2d6f0c3e8b11", Name: "admin", Role: "admin", Secret: "admin-geheim-2026", Active: true}
	Anna  = User{ID: "3f0c9a7e-1b2d-4e5f-8a9b-6c7d8e9f0a1b", Name: "anna", Role: "user", Secret: "anna-geheim-2026", Active: true}
	Gast  = User{ID: "7a1b2c3d-4e5f-4a6b-9c7d-8e9f0a1b2c3d", Name: "gast", Role: "guest", Secret: "gast-geheim-2026", Active: true}
	Bernd = User{ID: "9c8b7a6f-5e4d-4c3b-8a29-1f0e9d8c7b6a", Name: "bernd", Role: "user", Secret: "bernd-geheim-2026", Active: false}
)

// StandardUsers in a fixed order.
var StandardUsers = []User{Admin, Anna, Gast, Bernd}

// Session IDs of open sessions in the standard data.
const (
	AnnaSession  = "c1d2e3f4-a5b6-4c7d-8e9f-0a1b2c3d4e5f"
	AnnaSession2 = "d2e3f4a5-b6c7-4d8e-9f0a-1b2c3d4e5f60"
	GastSession  = "e3f4a5b6-c7d8-4e9f-8a1b-2c3d4e5f6a7b"
	AdminSession = "f4a5b6c7-d8e9-4f0a-9b2c-3d4e5f6a7b8c"
)

// Claims of a token; a missing key is a missing claim.
type Claims map[string]any

// For builds the claims of a valid token of the user in the session, issued at Now.
func For(u User, sessionID string) Claims {
	return Claims{
		"sub":  u.ID,
		"sid":  sessionID,
		"name": u.Name,
		"role": u.Role,
		"iss":  Issuer,
		"iat":  Now.Unix(),
		"exp":  Now.Add(TokenTTL).Unix(),
	}
}

// Standard is the claims of the standard token: anna, her open session, issued now, valid for 30 minutes.
func Standard() Claims { return For(Anna, AnnaSession) }

// IssuedAt moves iat and exp so the token was issued at t (exp = t + 30 min).
func (c Claims) IssuedAt(t time.Time) Claims {
	return c.With("iat", t.Unix()).With("exp", t.Add(TokenTTL).Unix())
}

// ExpiredFor makes the token expired by d at Now (exp = Now - d), otherwise unchanged.
func (c Claims) ExpiredFor(d time.Duration) Claims {
	return c.IssuedAt(Now.Add(-d - TokenTTL))
}

// With returns a copy with one claim set.
func (c Claims) With(key string, value any) Claims {
	out := c.copy()
	out[key] = value
	return out
}

// Without returns a copy without the claim.
func (c Claims) Without(key string) Claims {
	out := c.copy()
	delete(out, key)
	return out
}

func (c Claims) copy() Claims {
	out := make(Claims, len(c))
	for k, v := range c {
		out[k] = v
	}
	return out
}

// Sign signs the claims with the key (EdDSA, kid = key ID).
func Sign(k Key, c Claims) string { return SignWithKid(k, k.ID, c) }

// SignWithKid signs with the key but names kid in the header; an empty kid leaves it out.
func SignWithKid(k Key, kid string, c Claims) string {
	unsigned := encode(header("EdDSA", kid), c)
	return unsigned + "." + b64(ed25519.Sign(k.Private, []byte(unsigned)))
}

// SignNone builds a token with algorithm "none" and no signature.
func SignNone(kid string, c Claims) string {
	return encode(header("none", kid), c) + "."
}

// SignHS256 signs with HMAC-SHA256 and the secret (e.g. the public key bytes, the classic algorithm confusion).
func SignHS256(secret []byte, kid string, c Claims) string {
	unsigned := encode(header("HS256", kid), c)
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(unsigned))
	return unsigned + "." + b64(mac.Sum(nil))
}

// Tamper changes one character in the payload of a signed token.
func Tamper(token string) string {
	b := []byte(token)
	for i := range b {
		if b[i] == '.' {
			j := i + 5
			if b[j] == 'A' {
				b[j] = 'B'
			} else {
				b[j] = 'A'
			}
			break
		}
	}
	return string(b)
}

func header(alg, kid string) map[string]any {
	h := map[string]any{"alg": alg, "typ": "JWT"}
	if kid != "" {
		h["kid"] = kid
	}
	return h
}

func encode(h map[string]any, c Claims) string {
	hj, err := json.Marshal(h)
	if err != nil {
		panic(err)
	}
	cj, err := json.Marshal(c)
	if err != nil {
		panic(err)
	}
	return b64(hj) + "." + b64(cj)
}

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

// JWKS is the JSON Web Key Set of the public keys (RFC 7517/8037), as the auth service publishes it.
func JWKS(keys ...Key) []byte {
	type jwk struct {
		Kty string `json:"kty"`
		Crv string `json:"crv"`
		X   string `json:"x"`
		Kid string `json:"kid"`
		Alg string `json:"alg"`
		Use string `json:"use"`
	}
	set := struct {
		Keys []jwk `json:"keys"`
	}{Keys: []jwk{}}
	for _, k := range keys {
		set.Keys = append(set.Keys, jwk{Kty: "OKP", Crv: "Ed25519", X: b64(k.Public), Kid: k.ID, Alg: "EdDSA", Use: "sig"})
	}
	out, err := json.Marshal(set)
	if err != nil {
		panic(err)
	}
	return out
}

// ErrUnreachable is what the Source returns while it is set to fail.
var ErrUnreachable = errors.New("tokentest: key source unreachable")

// Source is a key source that returns the configured keys and counts its calls.
type Source struct {
	mu    sync.Mutex
	keys  []Key
	fail  bool
	calls int
}

// NewSource returns a source that delivers the keys.
func NewSource(keys ...Key) *Source { return &Source{keys: keys} }

// FetchKeys delivers the configured keys, or ErrUnreachable while failing.
func (s *Source) FetchKeys(context.Context) (map[string]ed25519.PublicKey, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls++
	if s.fail {
		return nil, ErrUnreachable
	}
	out := make(map[string]ed25519.PublicKey, len(s.keys))
	for _, k := range s.keys {
		out[k.ID] = k.Public
	}
	return out, nil
}

// SetKeys changes the keys delivered from now on.
func (s *Source) SetKeys(keys ...Key) { s.mu.Lock(); s.keys = keys; s.mu.Unlock() }

// SetFailing makes the source unreachable (true) or reachable again (false).
func (s *Source) SetFailing(fail bool) { s.mu.Lock(); s.fail = fail; s.mu.Unlock() }

// Calls is the number of calls since the last ResetCalls.
func (s *Source) Calls() int { s.mu.Lock(); defer s.mu.Unlock(); return s.calls }

// ResetCalls sets the call counter to 0.
func (s *Source) ResetCalls() { s.mu.Lock(); s.calls = 0; s.mu.Unlock() }

// Clock is a clock that starts at Now and only moves when told.
type Clock struct {
	mu sync.Mutex
	t  time.Time
}

// NewClock returns a clock at Now.
func NewClock() *Clock { return &Clock{t: Now} }

// Now is the current time of the clock.
func (c *Clock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }

// Set moves the clock to t.
func (c *Clock) Set(t time.Time) { c.mu.Lock(); c.t = t; c.mu.Unlock() }

// Advance moves the clock forward by d.
func (c *Clock) Advance(d time.Duration) { c.mu.Lock(); c.t = c.t.Add(d); c.mu.Unlock() }
