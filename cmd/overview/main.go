// Command overview generates (generate) or checks (check) the overview of a Go service, the gateway or the umbrella
// of a project (package overview); `make docs` and the check step of the gate call it. It also writes the start page
// of the coverage report (coverage).
//
//	overview generate|check service|gateway|umbrella <root> [-schema <tbls.json>] [-compose <compose.json>|-]
//	overview coverage <dir>
//
// -compose - reads the resolved Compose configuration from stdin. Exit 1: red (stale overview, error), 2: usage.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/ingogascher/go-service-kit/overview"
)

const usage = "usage: overview generate|check service|gateway|umbrella <root> [-schema <file>] [-compose <file>|-]\n" +
	"       overview coverage <dir>"

func main() {
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

func run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 2 && args[0] == "coverage" {
		return report(overview.CoverageReport(args[1]), stderr)
	}
	if len(args) < 3 || (args[0] != "generate" && args[0] != "check") {
		_, _ = fmt.Fprintln(stderr, usage)
		return 2
	}
	command, kind, root := args[0], overview.Kind(args[1]), args[2]
	flags := flag.NewFlagSet("overview", flag.ContinueOnError)
	flags.SetOutput(stderr)
	schema := flags.String("schema", "", "database schema as tbls JSON (service with migrations, generate)")
	composeFile := flags.String("compose", "", "resolved Compose configuration as JSON, - for stdin (umbrella)")
	if err := flags.Parse(args[3:]); err != nil {
		return 2
	}
	src := overview.Sources{Schema: *schema, Compose: *composeFile}
	if *composeFile == "-" {
		file, cleanup, err := fromStdin(stdin)
		if err != nil {
			return report(err, stderr)
		}
		defer cleanup()
		src.Compose = file
	}
	if command == "generate" {
		return report(overview.Generate(root, kind, src), stderr)
	}
	hint, err := overview.Check(root, kind, src)
	if hint != "" {
		_, _ = fmt.Fprintln(stdout, hint)
	}
	return report(err, stderr)
}

// fromStdin saves stdin to a temporary file.
func fromStdin(stdin io.Reader) (string, func(), error) {
	f, err := os.CreateTemp("", "overview-compose-*.json")
	if err != nil {
		return "", nil, err
	}
	cleanup := func() { _ = os.Remove(f.Name()) }
	_, err = io.Copy(f, stdin)
	if err = errors.Join(err, f.Close()); err != nil {
		cleanup()
		return "", nil, err
	}
	return f.Name(), cleanup, nil
}

func report(err error, stderr io.Writer) int {
	if err != nil {
		_, _ = fmt.Fprintln(stderr, err)
		return 1
	}
	return 0
}
