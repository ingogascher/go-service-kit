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
	"sync"
	"time"
)

// ListenAddress is LISTEN_ADDRESS or the default :8080.
func ListenAddress(getenv func(string) string) string {
	if address := getenv("LISTEN_ADDRESS"); address != "" {
		return address
	}
	return ":8080"
}

// Deadlines and limits of the server. There is deliberately no write deadline: it would also cut off long answers (a login
// hashing under load, a forward through the gateway, an event stream); the services bound their own work.
const (
	// readTimeout bounds reading head and body of a request (slow senders must not hold connections).
	readTimeout       = 15 * time.Second
	readHeaderTimeout = 10 * time.Second
	// idleTimeout closes a kept-alive connection without a next request.
	idleTimeout = 2 * time.Minute
	// maxHeaderBytes bounds request line and headers; Go answers 431 beyond it, before the handler. The path of a request
	// stays in memory until its trace is exported: with the 1 MB of Go a few dozen requests end a small service.
	maxHeaderBytes = 16 << 10
	// defaultStopTimeout is how long Serve waits for running requests when it stops.
	defaultStopTimeout = 10 * time.Second
)

// stoppingKey is the context key of the stop signal of the server.
type stoppingKey struct{}

// New is the HTTP server of the handler with the deadlines of the service: a request whose head and body have not
// fully arrived within 15 s is aborted, one with more than 16 KB of request line and headers gets 431. A handler may extend the deadline for its request
// (http.ResponseController.SetReadDeadline): the gateway does for a route with its own read timeout. Every request
// carries the stop signal of the server (Stopping).
func New(handler http.Handler) *http.Server {
	stopping := make(chan struct{})
	srv := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: readHeaderTimeout,
		ReadTimeout:       readTimeout,
		IdleTimeout:       idleTimeout,
		MaxHeaderBytes:    maxHeaderBytes,
		BaseContext: func(net.Listener) context.Context {
			return context.WithValue(context.Background(), stoppingKey{}, (<-chan struct{})(stopping))
		},
	}
	var once sync.Once
	srv.RegisterOnShutdown(func() { once.Do(func() { close(stopping) }) })
	return srv
}

// Stopping is closed when the server of the request (one of New) begins to stop: a handler that streams (an event
// stream) ends then, ordinary requests run to the end. Outside such a server it is never closed.
func Stopping(ctx context.Context) <-chan struct{} {
	stopping, _ := ctx.Value(stoppingKey{}).(<-chan struct{})
	return stopping
}

// Option changes how Serve runs.
type Option func(*settings)

type settings struct {
	stopTimeout time.Duration
}

// WithStopTimeout sets how long Serve waits for running requests when it stops (default 10 s).
func WithStopTimeout(d time.Duration) Option {
	return func(s *settings) { s.stopTimeout = d }
}

// Serve listens on the address and serves the handler until ctx ends; then it shuts down: event streams end at once,
// running requests have the stop timeout (10 s) to finish. Requests still running then are broken off and Serve
// returns the error of the timeout.
func Serve(ctx context.Context, logger *slog.Logger, address string, handler http.Handler, opts ...Option) error {
	s := settings{stopTimeout: defaultStopTimeout}
	for _, opt := range opts {
		opt(&s)
	}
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
	shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), s.stopTimeout)
	defer cancel()
	err = srv.Shutdown(shutdownCtx)
	if err != nil {
		_ = srv.Close()
	}
	if serveErr := <-served; !errors.Is(serveErr, http.ErrServerClosed) && err == nil {
		err = serveErr
	}
	logger.InfoContext(ctx, "service stopped", "event.name", "service.stopped")
	return err
}
