package gateway

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/ingogascher/go-service-kit/observability"
	"github.com/ingogascher/go-service-kit/server"
)

// Run starts the gateway of the project from the environment: configuration (the upstreams of its route table), log
// after the log contract on out, traces, keys, and the HTTP server on LISTEN_ADDRESS (default :8080) until ctx ends.
// It logs the start and the stop.
func Run(ctx context.Context, getenv func(string) string, out io.Writer, p Project) error {
	service, err := observability.ServiceFromEnv(getenv)
	if err != nil {
		return err
	}
	logger := observability.NewLogger(out, service)
	cfg, err := LoadConfig(getenv, upstreams(p.Routes)...)
	if err == nil {
		err = p.apply(&cfg)
	}
	if err != nil {
		observability.Error(ctx, logger, "configuration invalid", err)
		return err
	}
	g, err := New(cfg, p.Routes, logger)
	if err != nil {
		observability.Error(ctx, logger, "configuration invalid", err)
		return err
	}
	shutdownTracing, err := observability.SetupTracing(ctx, service, getenv)
	if err != nil {
		return err
	}
	defer func() { _ = shutdownTracing(context.WithoutCancel(ctx)) }()
	if err := g.LoadKeys(ctx); err != nil {
		logger.WarnContext(ctx, "public keys not loaded yet; requests with a token get 503 until they are", "event.name", "gateway.keys_missing")
	}
	return server.Serve(ctx, logger, server.ListenAddress(getenv), g.Handler())
}

// Main is the command of a gateway: serve (the default) or healthcheck. It does not return.
func Main(p Project) {
	if len(os.Args) > 1 && os.Args[1] == "healthcheck" {
		os.Exit(observability.Healthcheck(os.Getenv("LISTEN_ADDRESS")))
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := Run(ctx, os.Getenv, os.Stdout, p)
	stop()
	if err != nil {
		fmt.Fprintln(os.Stderr, "gateway:", err)
		os.Exit(1)
	}
}

// upstreams are the upstream services of the route table, each once, in their order.
func upstreams(routes []Route) []string {
	var out []string
	seen := map[string]bool{}
	for _, r := range routes {
		if !seen[r.Upstream] {
			seen[r.Upstream] = true
			out = append(out, r.Upstream)
		}
	}
	return out
}
