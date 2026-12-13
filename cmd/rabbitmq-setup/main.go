// Command rabbitmq-setup builds queues, users and rights of the stack from the event registry (package
// rabbitmqsetup); a one-shot service at the start of the stack.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/ingogascher/go-service-kit/rabbitmqsetup"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := rabbitmqsetup.Run(ctx, os.Getenv, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "rabbitmq-setup:", err)
		os.Exit(1)
	}
}
