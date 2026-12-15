package live

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"

	"github.com/ingogascher/go-service-kit/tokencheck"
)

// Project is what a live service of a project names: its role set and its route table.
type Project struct {
	// Roles is the role set of the project (nil: admin, user, guest).
	Roles []tokencheck.Role
	// Routes is the route table of the service with the live channel hub as handler. The overview of the service
	// reads it from the source: keep it a function in the command of the service that returns a literal
	// []tokencheck.Route.
	Routes func(hub http.Handler) []tokencheck.Route
}

// Main is the command of a live service: serve (the default, also for any other command) or healthcheck. It does not
// return.
func Main(_ Project) {
	panic("live: Main not implemented")
}

// Run starts the live service of the project from the environment until ctx ends.
func Run(_ context.Context, _ func(string) string, _ io.Writer, _ Project) error {
	return errors.New("live: Run not implemented")
}

// NewHandler is the HTTP handler of a live service of the project: its route table with the hub behind the token
// check of v.
func NewHandler(_ Project, _ *tokencheck.Verifier, _ http.Handler, _ *slog.Logger) (http.Handler, error) {
	return nil, errors.New("live: NewHandler not implemented")
}
