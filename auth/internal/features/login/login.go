// Package login signs a user in: name (regardless of case) and password give a new session and a token in
// the answer. Every failure answers the same; the time does not tell whether the name exists; the login brake and the
// limit of concurrent logins protect the password hashing.
package login

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"github.com/ingogascher/go-service-kit/clientaddr"
	"github.com/ingogascher/go-service-kit/jsonhttp"
	"github.com/ingogascher/go-service-kit/observability"
	"github.com/ingogascher/go-service-kit/tokencheck"

	"github.com/ingogascher/go-service-kit/auth/internal/shared/passwords"
	"github.com/ingogascher/go-service-kit/auth/internal/shared/throttle"
	"github.com/ingogascher/go-service-kit/auth/internal/shared/tokens"
	"github.com/ingogascher/go-service-kit/auth/internal/shared/users"
	"github.com/ingogascher/go-service-kit/auth/internal/shared/web"
)

// Event is the name of the login event in the log.
const Event = "auth.login"

// UserStore is what a login needs of the users (*users.Store): find a user by name, open a session.
type UserStore interface {
	ByName(ctx context.Context, name string) (users.User, error)
	OpenSession(ctx context.Context, userID, verified string) (string, error)
}

// Handler answers POST /auth/login.
type Handler struct {
	Users   UserStore
	Hasher  passwords.Hasher
	Brake   *throttle.Limiter
	Clients clientaddr.Resolver
	Issuer  *tokens.Issuer
	Logger  *slog.Logger
	// Slots limits concurrent logins (one token per running login); full: 503.
	Slots chan struct{}
	// DummyHash is verified for an unknown name, so the answer takes as long as for a known one.
	DummyHash string
	// Claims delivers the own claims of the project (nil: none); an error is 503 without a session.
	Claims tokens.ClaimSource
}

type request struct {
	Name     string `json:"name"`
	Password string `json:"password"`
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var req request
	if err := web.Decode(r, &req); err != nil || req.Name == "" || req.Password == "" {
		jsonhttp.Error(w, http.StatusBadRequest, "invalid_request")
		return
	}
	// A name against the rule cannot exist: answered like an unknown name, before database, hashing and brake (it
	// leaves no entry there).
	if users.CheckName(req.Name) != nil {
		web.Event(r.Context(), h.Logger, Event, "", web.ResultFailure, slog.String("reason", "invalid_name"))
		jsonhttp.Error(w, http.StatusUnauthorized, "invalid_credentials")
		return
	}
	select {
	case h.Slots <- struct{}{}:
		defer func() { <-h.Slots }()
	default:
		jsonhttp.Error(w, http.StatusServiceUnavailable, "busy")
		return
	}
	ctx := r.Context()
	addr := h.Clients.ClientAddress(r)
	user, err := h.Users.ByName(ctx, req.Name)
	if err != nil && !errors.Is(err, users.ErrNotFound) {
		observability.Error(ctx, h.Logger, "login failed", err)
		jsonhttp.Error(w, http.StatusServiceUnavailable, "unavailable")
		return
	}
	known := err == nil
	if !h.Brake.Allowed(req.Name, addr) {
		web.Event(ctx, h.Logger, Event, user.ID, web.ResultLocked)
		web.RetryAfter(w, h.Brake.RetryAfter(req.Name, addr))
		jsonhttp.Error(w, http.StatusTooManyRequests, "too_many_attempts")
		return
	}
	if !h.passwordMatches(ctx, req, addr, user, known) {
		jsonhttp.Error(w, http.StatusUnauthorized, "invalid_credentials")
		return
	}
	ownClaims, err := ownClaims(ctx, h.Claims, user.ID)
	if err != nil {
		observability.Error(ctx, h.Logger, "login failed: own claims", err)
		jsonhttp.Error(w, http.StatusServiceUnavailable, "unavailable")
		return
	}
	h.Brake.Success(req.Name, addr)
	h.openSession(w, r, user, ownClaims)
}

// passwordMatches verifies the password — against a dummy hash for an unknown name, so both take the same time — and
// counts a failure for the login brake.
func (h *Handler) passwordMatches(ctx context.Context, req request, addr string, user users.User, known bool) bool {
	hash := h.DummyHash
	if known {
		hash = user.PasswordHash
	}
	ok, err := h.Hasher.Verify(req.Password, hash)
	if err == nil && ok && known && user.Active {
		return true
	}
	h.Brake.Failure(req.Name, addr)
	if known {
		web.Event(ctx, h.Logger, Event, user.ID, web.ResultFailure)
	} else {
		web.Event(ctx, h.Logger, Event, "", web.ResultFailure, slog.String("reason", "unknown_name"))
	}
	return false
}

// openSession opens a session, issues its token and answers with identity and token.
func (h *Handler) openSession(w http.ResponseWriter, r *http.Request, user users.User, ownClaims map[string]any) {
	ctx := r.Context()
	sessionID, err := h.Users.OpenSession(ctx, user.ID, user.PasswordHash)
	if errors.Is(err, users.ErrPasswordChanged) {
		web.Event(ctx, h.Logger, Event, user.ID, web.ResultFailure)
		jsonhttp.Error(w, http.StatusUnauthorized, "invalid_credentials")
		return
	}
	if err != nil {
		observability.Error(ctx, h.Logger, "login failed", err)
		jsonhttp.Error(w, http.StatusServiceUnavailable, "unavailable")
		return
	}
	token, exp, err := h.Issuer.Issue(tokens.Subject{UserID: user.ID, Name: user.Name, Role: user.Role,
		MustChangePassword: user.MustChangePassword, Claims: ownClaims}, sessionID)
	if err != nil {
		observability.Error(ctx, h.Logger, "login failed", err)
		jsonhttp.Error(w, http.StatusServiceUnavailable, "unavailable")
		return
	}
	web.Event(ctx, h.Logger, Event, user.ID, web.ResultSuccess)
	jsonhttp.Write(w, http.StatusOK, tokencheck.NewTokenBody(web.IdentityOf(user), token, exp))
}

// ownClaims are the own claims of the project for the user, none without a source.
func ownClaims(ctx context.Context, source tokens.ClaimSource, userID string) (map[string]any, error) {
	if source == nil {
		return nil, nil
	}
	return source(ctx, userID)
}
