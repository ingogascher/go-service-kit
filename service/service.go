// Package service is the start of a Go service of a project from its environment: log after the log contract,
// traces, the token check with the public keys of the auth service and the connection to RabbitMQ. A service names
// only its role set; its routes, receivers and commands stay its own.
package service

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/ingogascher/go-service-kit/messaging"
	"github.com/ingogascher/go-service-kit/observability"
	"github.com/ingogascher/go-service-kit/tokencheck"
)

// Defaults of the start.
const (
	// DefaultAuthServiceURL is the auth service without AUTH_SERVICE_URL.
	DefaultAuthServiceURL = "http://auth-service:8080"
	// DefaultTokenIssuer is the issuer of the tokens without AUTH_TOKEN_ISSUER.
	DefaultTokenIssuer = "auth-service"
	// keysTimeout bounds one call for the public keys of the auth service.
	keysTimeout = 10 * time.Second
)

// Setup is what a service starts from its environment.
type Setup struct {
	// Logger writes log lines after the log contract.
	Logger *slog.Logger
	// Verifier checks the tokens of the auth service against the role set.
	Verifier *tokencheck.Verifier
	// Messaging is the connection to RabbitMQ; it connects in the background and reconnects.
	Messaging *messaging.Client

	shutdownTracing func(context.Context) error
}

// FromEnv starts the parts of a service from the environment (getenv) with its role set (nil: admin, user, guest),
// logging on out:
//   - the log after the log contract and the traces (OTEL_SERVICE_NAME, OTEL_RESOURCE_ATTRIBUTES, OTEL_*);
//   - the connection to RabbitMQ (RABBITMQ_URL, RABBITMQ_USER, RABBITMQ_PASSWORD, RABBITMQ_RETRY_INTERVAL), which
//     comes in the background;
//   - the token check with the keys of the auth service (AUTH_SERVICE_URL, default http://auth-service:8080) for
//     tokens of the issuer AUTH_TOKEN_ISSUER (default auth-service). FromEnv does not fetch the keys: the service
//     calls LoadKeys once nothing else can refuse its start.
//
// A role set with a name that is no role name or a role twice, and a missing or invalid setting, is an error naming
// it: the service does not start. Close ends what FromEnv started.
func FromEnv(ctx context.Context, getenv func(string) string, out io.Writer, roles []tokencheck.Role) (*Setup, error) {
	if err := tokencheck.CheckRoles(roles); err != nil {
		return nil, err
	}
	info, err := observability.ServiceFromEnv(getenv)
	if err != nil {
		return nil, err
	}
	logger := observability.NewLogger(out, info)
	mq, err := messaging.ConfigFromEnv(getenv, logger)
	if err != nil {
		return nil, err
	}
	shutdownTracing, err := observability.SetupTracing(ctx, logger, info, getenv)
	if err != nil {
		return nil, err
	}
	return &Setup{
		Logger:          logger,
		Messaging:       messaging.Connect(ctx, mq),
		Verifier:        verifier(getenv, roles),
		shutdownTracing: shutdownTracing,
	}, nil
}

// verifier checks tokens with the public keys of the auth service; until they are loaded (LoadKeys), requests with a
// token get 503.
func verifier(getenv func(string) string, roles []tokencheck.Role) *tokencheck.Verifier {
	authURL := orDefault(getenv("AUTH_SERVICE_URL"), DefaultAuthServiceURL)
	issuer := orDefault(getenv("AUTH_TOKEN_ISSUER"), DefaultTokenIssuer)
	client := &http.Client{Transport: observability.Transport(nil), Timeout: keysTimeout}
	return tokencheck.NewVerifier(tokencheck.JWKSSource{URL: authURL + "/.well-known/jwks.json", Client: client},
		tokencheck.Config{Issuer: issuer, Roles: roles})
}

// LoadKeys fetches the public keys of the auth service (one call, at most 10 s). Without them the service starts
// anyway: it logs service.keys_missing and answers a request with a token 503 until the keys come. A service calls it
// once nothing else can refuse its start, before it serves.
func (s *Setup) LoadKeys(ctx context.Context) {
	if err := s.Verifier.LoadKeys(ctx); err != nil {
		observability.Error(ctx, s.Logger, "public keys not loaded yet; requests get 503 until they are", err,
			"event.name", "service.keys_missing")
	}
}

func orDefault(value, fallback string) string {
	if value == "" {
		return fallback
	}
	return value
}

// Close ends the connection to RabbitMQ and flushes the traces.
func (s *Setup) Close() {
	s.Messaging.Close()
	_ = s.shutdownTracing(context.Background())
}
