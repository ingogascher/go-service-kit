// Package refresh renews an access token: only for an existing, open session of an active user within the maximum
// session age, with a token signed by a known key that expired at most the idle timeout ago. Name, role and
// whether the start password has to be changed come from the database.
package refresh

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/ingogascher/go-service-kit/tokencheck"

	"github.com/ingogascher/go-service-kit/auth/internal/shared/tokens"
)

// Session is a session with its user as the store knows it.
//
// overview:data
type Session struct {
	UserID     string
	CreatedAt  time.Time
	Ended      bool
	UserName   string
	UserRole   tokencheck.Role
	UserActive bool
	// MustChangePassword: the user has a start password.
	MustChangePassword bool
}

// ErrNotFound: the store has no such session.
var ErrNotFound = errors.New("refresh: session not found")

// ErrRejected: the token is not renewed.
var ErrRejected = errors.New("refresh: rejected")

// Store looks up sessions.
type Store interface {
	Session(ctx context.Context, sessionID string) (Session, error)
}

// Rules of renewing.
type Rules struct {
	MaxAge      time.Duration // since login
	IdleTimeout time.Duration // since the expiry of the token
}

// Result of a renewal.
type Result struct {
	Token     string
	ExpiresAt time.Time
	Identity  tokencheck.Identity
}

// Service renews tokens.
type Service struct {
	store    Store
	verifier *tokencheck.Verifier
	issuer   *tokens.Issuer
	rules    Rules
	now      func() time.Time
	// Claims delivers the own claims of the project (nil: none); set with WithClaims.
	claims tokens.ClaimSource
}

// WithClaims lets the renewal add the own claims of the project, read anew for every token.
func (s *Service) WithClaims(source tokens.ClaimSource) *Service {
	s.claims = source
	return s
}

// NewService returns the renewal with its store, the verifier of the service's own keys, the issuer, rules and clock.
func NewService(store Store, verifier *tokencheck.Verifier, issuer *tokens.Issuer, rules Rules, now func() time.Time) *Service {
	if now == nil {
		now = time.Now
	}
	return &Service{store: store, verifier: verifier, issuer: issuer, rules: rules, now: now}
}

// Refresh renews the token or returns ErrRejected.
func (s *Service) Refresh(ctx context.Context, raw string) (Result, error) {
	id, err := s.verifier.Verify(ctx, raw)
	switch {
	case errors.Is(err, tokencheck.ErrExpired):
		if s.now().Sub(id.ExpiresAt) > s.rules.IdleTimeout {
			return Result{}, ErrRejected
		}
	case err != nil:
		return Result{}, ErrRejected
	}
	session, err := s.store.Session(ctx, id.SessionID)
	if errors.Is(err, ErrNotFound) {
		return Result{}, ErrRejected
	}
	if err != nil {
		return Result{}, fmt.Errorf("refresh: %w", err)
	}
	if session.Ended || !session.UserActive || session.UserID != id.UserID || s.now().Sub(session.CreatedAt) > s.rules.MaxAge {
		return Result{}, ErrRejected
	}
	subject := tokens.Subject{UserID: session.UserID, Name: session.UserName, Role: session.UserRole,
		MustChangePassword: session.MustChangePassword}
	if s.claims != nil {
		if subject.Claims, err = s.claims(ctx, session.UserID); err != nil {
			return Result{}, fmt.Errorf("refresh: own claims: %w", err)
		}
	}
	token, exp, err := s.issuer.Issue(subject, id.SessionID)
	if err != nil {
		return Result{}, fmt.Errorf("refresh: %w", err)
	}
	return Result{Token: token, ExpiresAt: exp, Identity: tokencheck.Identity{
		UserID: subject.UserID, Name: subject.Name, Role: subject.Role, SessionID: id.SessionID, ExpiresAt: exp,
		MustChangePassword: subject.MustChangePassword,
	}}, nil
}
