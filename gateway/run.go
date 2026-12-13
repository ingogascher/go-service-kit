package gateway

import (
	"context"
	"io"

	"github.com/ingogascher/go-service-kit/observability"
	"github.com/ingogascher/go-service-kit/server"
)

// Run starts the gateway from the environment: configuration, log after the log contract on out, traces, keys, and
// the HTTP server on LISTEN_ADDRESS (default :8080) until ctx ends. It logs the start and the stop.
func Run(ctx context.Context, getenv func(string) string, out io.Writer) error {
	service, err := observability.ServiceFromEnv(getenv)
	if err != nil {
		return err
	}
	logger := observability.NewLogger(out, service)
	cfg, err := LoadConfig(getenv)
	if err != nil {
		observability.Error(ctx, logger, "configuration invalid", err)
		return err
	}
	shutdownTracing, err := observability.SetupTracing(ctx, service, getenv)
	if err != nil {
		return err
	}
	defer func() { _ = shutdownTracing(context.WithoutCancel(ctx)) }()
	g := New(cfg, logger)
	if err := g.LoadKeys(ctx); err != nil {
		logger.WarnContext(ctx, "public keys not loaded yet; requests with a token get 503 until they are", "event.name", "gateway.keys_missing")
	}
	return server.Serve(ctx, logger, server.ListenAddress(getenv), g.Handler())
}
