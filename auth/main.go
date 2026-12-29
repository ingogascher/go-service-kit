package auth

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/ingogascher/go-service-kit/observability"
)

// Main is the command of the auth service of a project with its options: serve (the default), migrate (the database
// migrations of the module and then of the project), schema (the data model after them as JSON, for the overview), seed
// and seed-large (the test users of the project, only in dev and test) or healthcheck (the health endpoint).
func Main(opts Options) {
	command := "serve"
	if len(os.Args) > 1 {
		command = os.Args[1]
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	var err error
	switch command {
	case "healthcheck":
		stop()
		os.Exit(observability.Healthcheck(os.Getenv("LISTEN_ADDRESS")))
	case "migrate":
		err = Migrate(ctx, os.Getenv, os.Stdout, opts)
	case "schema":
		err = WriteSchema(ctx, os.Stdout, opts.Migrations)
	case "seed":
		err = SeedTestUsers(ctx, os.Getenv, os.Stdout, opts)
	case "seed-large":
		err = SeedLargeTestSet(ctx, os.Getenv, os.Stdout, opts)
	case "serve":
		err = Run(ctx, os.Getenv, os.Stdout, opts)
	default:
		err = fmt.Errorf("unknown command %q (serve, migrate, schema, seed, seed-large, healthcheck)", command)
	}
	stop()
	if err != nil {
		fmt.Fprintln(os.Stderr, "auth-service:", err)
		os.Exit(1)
	}
}
