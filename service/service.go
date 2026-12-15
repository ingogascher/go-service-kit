// Package service is the start of a Go service of a project from its environment: log after the log contract,
// traces, the token check with the public keys of the auth service and the connection to RabbitMQ. A service names
// only its role set; its routes, receivers and commands stay its own.
package service

import (
	"context"
	"errors"
	"io"
	"log/slog"

	"github.com/ingogascher/go-service-kit/messaging"
	"github.com/ingogascher/go-service-kit/tokencheck"
)

// Setup is what a service starts from its environment.
type Setup struct {
	// Logger writes log lines after the log contract.
	Logger *slog.Logger
	// Verifier checks the tokens of the auth service against the role set.
	Verifier *tokencheck.Verifier
	// Messaging is the connection to RabbitMQ; it connects in the background.
	Messaging *messaging.Client
}

// FromEnv starts the parts of a service from the environment (getenv) with its role set (nil: admin, user, guest),
// logging on out.
func FromEnv(_ context.Context, _ func(string) string, _ io.Writer, _ []tokencheck.Role) (*Setup, error) {
	return nil, errors.New("service: FromEnv not implemented")
}

// Close ends the connection to RabbitMQ and flushes the traces.
func (s *Setup) Close() {
	panic("service: Close not implemented")
}
