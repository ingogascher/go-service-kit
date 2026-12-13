// Command contracts writes the events of the module go-service-kit into the registry of a contract repository
// (sync) or checks that the registry still has them as the module does (check):
//
//	go run github.com/ingogascher/go-service-kit/cmd/contracts sync [-publisher auth-service] <registry>
//	go run github.com/ingogascher/go-service-kit/cmd/contracts check <registry>
//
// <registry> is the directory with event-registry.yaml. Exit 0 when done or the same, 1 with the finding.
package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/ingogascher/go-service-kit/contracts"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: contracts sync [-publisher <name>] <registry> | contracts check <registry>")
	}
	flags := flag.NewFlagSet(args[0], flag.ContinueOnError)
	publisher := flags.String("publisher", contracts.DefaultPublisher, "name of the auth service in the registry")
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	if flags.NArg() != 1 {
		return fmt.Errorf("contracts %s: exactly one registry directory", args[0])
	}
	switch args[0] {
	case "sync":
		return contracts.Sync(flags.Arg(0), *publisher)
	case "check":
		return contracts.Compare(flags.Arg(0))
	}
	return fmt.Errorf("contracts: unknown command %q (sync, check)", args[0])
}
