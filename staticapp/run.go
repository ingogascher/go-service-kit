package staticapp

import (
	"context"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/ingogascher/go-service-kit/observability"
	"github.com/ingogascher/go-service-kit/server"
)

const defaultDir = "/srv/app"

// Run serves the app in STATIC_APP_DIR (default /srv/app) on LISTEN_ADDRESS (default :8080) until ctx ends, with logs
// after the log contract on out and traces. STATIC_APP_NOT_PAGES names the paths that are no pages (/api,/auth),
// STATIC_APP_MEDIA_HOSTS the hosts audio and video may come from (video.example.org).
func Run(ctx context.Context, getenv func(string) string, out io.Writer) error {
	service, err := observability.ServiceFromEnv(getenv)
	logger := observability.NewLogger(out, service)
	if err != nil {
		observability.Error(ctx, logger, "configuration invalid", err)
		return err
	}
	dir := getenv("STATIC_APP_DIR")
	if dir == "" {
		dir = defaultDir
	}
	handler, err := Handler(os.DirFS(dir), entries(getenv("STATIC_APP_NOT_PAGES")), entries(getenv("STATIC_APP_MEDIA_HOSTS"))...)
	if err != nil {
		observability.Error(ctx, logger, "configuration invalid", err)
		return err
	}
	shutdownTracing, err := observability.SetupTracing(ctx, logger, service, getenv)
	if err != nil {
		observability.Error(ctx, logger, "tracing not started", err)
		return err
	}
	defer func() { _ = shutdownTracing(context.WithoutCancel(ctx)) }()
	err = server.Serve(ctx, logger, server.ListenAddress(getenv), observability.Middleware(logger, handler))
	if err != nil {
		observability.Error(ctx, logger, "server failed", err)
	}
	return err
}

// entries reads a list separated by commas.
func entries(list string) []string {
	var out []string
	for _, p := range strings.Split(list, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// Main is the command: serve (the default) or healthcheck. It does not return; what goes wrong is a line of the log.
func Main() {
	if len(os.Args) > 1 && os.Args[1] == "healthcheck" {
		os.Exit(observability.Healthcheck(os.Getenv("LISTEN_ADDRESS")))
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := Run(ctx, os.Getenv, os.Stdout)
	stop()
	if err != nil {
		os.Exit(1)
	}
}
