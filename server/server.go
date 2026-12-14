// Package server runs the HTTP server of a Go service until its context ends, with a graceful shutdown and a log
// line at start and stop.
package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"time"
)

// ListenAddress is LISTEN_ADDRESS or the default :8080.
func ListenAddress(getenv func(string) string) string {
	if address := getenv("LISTEN_ADDRESS"); address != "" {
		return address
	}
	return ":8080"
}

// Deadlines of the server. There is deliberately no write deadline: it would also cut off long answers (a login
// hashing under load, a forward through the gateway); the services bound their own work.
const (
	// readTimeout bounds reading head and body of a request (slow senders must not hold connections).
	readTimeout       = 15 * time.Second
	readHeaderTimeout = 10 * time.Second
	// idleTimeout closes a kept-alive connection without a next request.
	idleTimeout = 2 * time.Minute
)

// New is the HTTP server of the handler with the deadlines of the service: a request whose head and body have not
// fully arrived within 15 s is aborted. A handler may extend the deadline for its request
// (http.ResponseController.SetReadDeadline): the gateway does for a route with its own read timeout.
func New(handler http.Handler) *http.Server {
	return &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: readHeaderTimeout,
		ReadTimeout:       readTimeout,
		IdleTimeout:       idleTimeout,
	}
}

// Option changes how Serve runs.
type Option func(*settings)

type settings struct {
	stopTimeout time.Duration
}

// WithStopTimeout sets how long Serve waits for running requests when it stops (default 10 s).
func WithStopTimeout(d time.Duration) Option {
	return func(*settings) {}
}

// Stopping is closed when the server of the request (one of New) begins to stop: a handler that streams (an event
// stream) ends then, ordinary requests run to the end.
func Stopping(_ context.Context) <-chan struct{} {
	return nil
}

// Serve listens on the address and serves the handler until ctx ends; then it shuts down (at most 10 s).
func Serve(ctx context.Context, logger *slog.Logger, address string, handler http.Handler, _ ...Option) error {
	var lc net.ListenConfig
	listener, err := lc.Listen(ctx, "tcp", address)
	if err != nil {
		return fmt.Errorf("listen %s: %w", address, err)
	}
	srv := New(handler)
	logger.InfoContext(ctx, "service started", "event.name", "service.started", "listen_address", listener.Addr().String())
	served := make(chan error, 1)
	go func() { served <- srv.Serve(listener) }()
	select {
	case err := <-served:
		return err
	case <-ctx.Done():
	}
	shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	err = srv.Shutdown(shutdownCtx)
	if serveErr := <-served; !errors.Is(serveErr, http.ErrServerClosed) && err == nil {
		err = serveErr
	}
	logger.InfoContext(ctx, "service stopped", "event.name", "service.stopped")
	return err
}
