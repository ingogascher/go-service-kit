// Package contracts brings the events of the module into the registry of a project's contract repository and checks
// that they are still the module's: schema, examples and counterexamples of each event (package auth/events) under
// events/, and its entry in event-registry.yaml with the auth service as publisher. The command contracts
// (cmd/contracts) runs Sync; a contract test of the auth service runs Compare.
package contracts

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/ingogascher/go-service-kit/auth/events"
	"github.com/ingogascher/go-service-kit/rabbitmqsetup"
)

// SyncCommand is the command that writes the events of the module into a registry (named in every finding).
const SyncCommand = "go run github.com/ingogascher/go-service-kit/cmd/contracts sync <registry>"

// DefaultPublisher is the name of the auth service in the registry unless the project names another.
const DefaultPublisher = "auth-service"

const (
	registryFile = "event-registry.yaml"
	eventsDir    = "events"
	dirMode      = 0o750
	fileMode     = 0o644
)

// moduleFile is a file of an event of the module.
type moduleFile struct {
	event, name string
	content     []byte
}

// Sync writes schema, examples and counterexamples of every event of the module into the registry in dir (the
// directory with event-registry.yaml) and enters the event with the publisher. Consumers of an entry stay; other
// entries, comments and files stay as they are; a registry that already has the module's state is not changed. An
// event entered with another publisher, or a directory without registry, is an error and nothing is written.
func Sync(dir, publisher string) error {
	raw, reg, err := readRegistry(dir)
	if err != nil {
		return err
	}
	var missing []string
	for _, event := range events.Names {
		entry, ok := reg.Events[event]
		switch {
		case !ok:
			missing = append(missing, event)
		case entry.Publisher != publisher:
			return fmt.Errorf("contracts: %s is entered with the publisher %s, not %s; nothing written", event, entry.Publisher, publisher)
		}
	}
	if len(missing) > 0 && !strings.HasPrefix(lastTopLevelKey(raw), "events:") {
		return fmt.Errorf("contracts: %s: events: is not the last top-level key; enter %s by hand", registryFile, strings.Join(missing, ", "))
	}
	files, err := moduleFiles()
	if err != nil {
		return err
	}
	for _, f := range files {
		if err := writeIfChanged(filepath.Join(dir, eventsDir, f.name), f.content); err != nil {
			return err
		}
	}
	if len(missing) == 0 {
		return nil
	}
	var entries strings.Builder
	if !bytes.HasSuffix(raw, []byte("\n")) {
		entries.WriteString("\n")
	}
	for _, event := range missing {
		fmt.Fprintf(&entries, "  %s:\n    publisher: %s\n    consumers: []\n", event, publisher)
	}
	return os.WriteFile(filepath.Join(dir, registryFile), append(raw, entries.String()...), fileMode) //nolint:gosec // G306: a file of the contract repository
}

// Compare tells whether schema, examples and counterexamples of every event of the module in the registry in dir are
// those of the module; the error names the event, the file and SyncCommand.
func Compare(dir string) error {
	_, reg, err := readRegistry(dir)
	if err != nil {
		return err
	}
	var findings []error
	for _, event := range events.Names {
		if _, ok := reg.Events[event]; !ok {
			findings = append(findings, fmt.Errorf("%s: not in %s", event, registryFile))
		}
	}
	files, err := moduleFiles()
	if err != nil {
		return err
	}
	for _, f := range files {
		path := filepath.ToSlash(filepath.Join(eventsDir, f.name))
		got, err := os.ReadFile(filepath.Join(dir, path)) //nolint:gosec // G304: a file of the contract repository
		switch {
		case errors.Is(err, fs.ErrNotExist):
			findings = append(findings, fmt.Errorf("%s: %s missing", f.event, path))
		case err != nil:
			return err
		case !bytes.Equal(got, f.content):
			findings = append(findings, fmt.Errorf("%s: %s differs from the module", f.event, path))
		}
	}
	if len(findings) == 0 {
		return nil
	}
	return fmt.Errorf("contracts: the registry differs from the module go-service-kit (%s):\n%w", SyncCommand, errors.Join(findings...))
}

// readRegistry reads event-registry.yaml in dir.
func readRegistry(dir string) ([]byte, rabbitmqsetup.Registry, error) {
	raw, err := os.ReadFile(filepath.Join(dir, registryFile)) //nolint:gosec // G304: the registry named by the caller
	if err != nil {
		return nil, rabbitmqsetup.Registry{}, fmt.Errorf("contracts: no registry in %s: %w", dir, err)
	}
	reg, err := rabbitmqsetup.ParseRegistry(raw)
	if err != nil {
		return nil, rabbitmqsetup.Registry{}, fmt.Errorf("contracts: %s: %w", registryFile, err)
	}
	return raw, reg, nil
}

// moduleFiles are the files of every event of the module.
func moduleFiles() ([]moduleFile, error) {
	var out []moduleFile
	for _, event := range events.Names {
		names, err := fs.Glob(events.Files, event+".*.json")
		if err != nil {
			return nil, err
		}
		for _, name := range names {
			content, err := fs.ReadFile(events.Files, name)
			if err != nil {
				return nil, err
			}
			out = append(out, moduleFile{event: event, name: name, content: content})
		}
	}
	return out, nil
}

// writeIfChanged writes the file unless it already has the content.
func writeIfChanged(path string, content []byte) error {
	if got, err := os.ReadFile(path); err == nil && bytes.Equal(got, content) { //nolint:gosec // G304: inside the registry
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), dirMode); err != nil {
		return err
	}
	return os.WriteFile(path, content, fileMode) //nolint:gosec // G306: a file of the contract repository
}

// lastTopLevelKey is the last line of the YAML that starts a top-level key.
func lastTopLevelKey(raw []byte) string {
	last := ""
	for _, line := range strings.Split(string(raw), "\n") {
		if line != "" && line[0] != ' ' && line[0] != '#' && line[0] != '\t' {
			last = line
		}
	}
	return last
}
