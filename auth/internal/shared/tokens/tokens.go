// Package tokens issues the access tokens of the auth service: EdDSA (Ed25519) with the key ID in the header and the
// claims sub, sid, name, role, iss, iat and exp, and must_change_password while the user has a start password.
package tokens

import (
	"context"
	"crypto/ed25519"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/ingogascher/go-service-kit/tokencheck"
)

// Key is a signing key with its key ID.
type Key struct {
	ID      string
	Private ed25519.PrivateKey
}

// Public is the public half of the key.
func (k Key) Public() ed25519.PublicKey { return k.Private.Public().(ed25519.PublicKey) }

// ParseKey reads a private key from the project environment (PKCS #8, DER, base64).
func ParseKey(id, pkcs8Base64 string) (Key, error) {
	if id == "" {
		return Key{}, errors.New("key ID is empty")
	}
	der, err := base64.StdEncoding.DecodeString(pkcs8Base64)
	if err != nil {
		return Key{}, errors.New("not base64")
	}
	parsed, err := x509.ParsePKCS8PrivateKey(der)
	if err != nil {
		return Key{}, errors.New("not a PKCS #8 private key")
	}
	private, ok := parsed.(ed25519.PrivateKey)
	if !ok {
		return Key{}, errors.New("not an Ed25519 key")
	}
	return Key{ID: id, Private: private}, nil
}

// Subject is who a token is issued for.
type Subject struct {
	UserID string
	Name   string
	Role   tokencheck.Role
	// MustChangePassword: the user has a start password.
	MustChangePassword bool
	// Claims are the own claims of the project (none of the fixed names), added to the token.
	Claims map[string]any
}

// ClaimSource delivers the own claims of the project for a user; nil: none.
type ClaimSource func(ctx context.Context, userID string) (map[string]any, error)

// Issuer signs new tokens with the current key.
type Issuer struct {
	key    Key
	issuer string
	ttl    time.Duration
	now    func() time.Time
}

// NewIssuer returns an issuer with the current key, the issuer name and the lifetime of a token.
func NewIssuer(key Key, issuer string, ttl time.Duration, now func() time.Time) *Issuer {
	if now == nil {
		now = time.Now
	}
	return &Issuer{key: key, issuer: issuer, ttl: ttl, now: now}
}

// Issue signs a token for the subject in the session; it returns the token and its expiry.
func (i *Issuer) Issue(s Subject, sessionID string) (string, time.Time, error) {
	now := i.now().Truncate(time.Second)
	exp := now.Add(i.ttl)
	c := jwt.MapClaims{}
	for k, v := range s.Claims {
		c[k] = v
	}
	c["sub"], c["iss"], c["iat"], c["exp"] = s.UserID, i.issuer, now.Unix(), exp.Unix()
	c["sid"], c["name"], c["role"] = sessionID, s.Name, string(s.Role)
	if s.MustChangePassword {
		c["must_change_password"] = true
	}
	token := jwt.NewWithClaims(jwt.SigningMethodEdDSA, c)
	token.Header["kid"] = i.key.ID
	raw, err := token.SignedString(i.key.Private)
	if err != nil {
		return "", time.Time{}, err
	}
	return raw, exp, nil
}
