package live

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"

	"github.com/ingogascher/go-service-kit/jsonhttp"
	"github.com/ingogascher/go-service-kit/observability"
	"github.com/ingogascher/go-service-kit/server"
	"github.com/ingogascher/go-service-kit/service"
	"github.com/ingogascher/go-service-kit/tokencheck"
)

// Project is what a live service of a project names: its role set and its route table.
type Project struct {
	// Roles is the role set of the project (nil: admin, user, guest); every role of a live event must be in it.
	Roles []tokencheck.Role
	// Routes is the route table of the service with the live channel hub as handler. The overview of the service
	// reads it from the source: keep it a function in the command of the service that returns a literal
	// []tokencheck.Route.
	Routes func(hub http.Handler) []tokencheck.Route
}

// Main is the command of a live service: healthcheck (asks the health endpoint at LISTEN_ADDRESS) or serve (the
// default; any other command serves as well). It returns only after a clean stop; otherwise it exits the process
// (exit code of healthcheck, 1 after an error).
func Main(p Project) {
	if len(os.Args) > 1 && os.Args[1] == "healthcheck" {
		os.Exit(observability.Healthcheck(os.Getenv("LISTEN_ADDRESS")))
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := Run(ctx, os.Getenv, os.Stdout, p)
	stop()
	if err != nil {
		fmt.Fprintln(os.Stderr, "live-service:", err)
		os.Exit(1)
	}
}

// Run starts the live service of the project from the environment: the live events with their roles (LIVE_EVENTS),
// the parts of the service (service.FromEnv), the route table behind the token check, the live events from RabbitMQ,
// the public keys of the auth service (Setup.LoadKeys) and the HTTP server on LISTEN_ADDRESS (default :8080) until ctx
// ends. A live event without a role or with a role outside the role set, a route table the module rejects or a
// project without one, or a live event without a queue of this service (the registry does not name it as consumer)
// stops the start before the keys are fetched; the error names the event or the route.
func Run(ctx context.Context, getenv func(string) string, out io.Writer, p Project) error {
	events, err := EventsFromEnv(getenv)
	if err != nil {
		return err
	}
	if err := CheckEvents(events, p.Roles); err != nil {
		return err
	}
	setup, err := service.FromEnv(ctx, getenv, out, p.Roles)
	if err != nil {
		return err
	}
	defer setup.Close()
	hub, err := New(Config{Events: events, Roles: p.Roles, Logger: setup.Logger})
	if err != nil {
		return err
	}
	h, err := NewHandler(p, setup.Verifier, hub, setup.Logger)
	if err != nil {
		return err
	}
	if err := hub.Start(ctx, setup.Messaging); err != nil {
		return err
	}
	setup.LoadKeys(ctx)
	return server.Serve(ctx, setup.Logger, server.ListenAddress(getenv), h)
}

// NewHandler is the HTTP handler of a live service of the project: health and its route table with the hub behind
// the token check of v, a log line per request. A project without a route table, or a route table the module rejects
// (a route neither public nor with roles, a role outside the role set, a route twice), is an error naming it: the
// service does not start.
func NewHandler(p Project, v *tokencheck.Verifier, hub http.Handler, logger *slog.Logger) (http.Handler, error) {
	if p.Routes == nil {
		return nil, errors.New("live: the project names no route table (Project.Routes)")
	}
	mux := jsonhttp.NewServeMux()
	if err := tokencheck.Register(mux, v, p.Routes(hub)); err != nil {
		return nil, err
	}
	return observability.Middleware(logger, mux), nil
}
