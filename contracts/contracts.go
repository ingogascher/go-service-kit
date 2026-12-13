// Package contracts brings the events of the module into the registry of a project's contract repository and checks
// that they are still the module's: schema, examples and counterexamples of each event (package auth/events) under
// events/, and its entry in event-registry.yaml with the auth service as publisher. The command contracts
// (cmd/contracts) runs Sync; a contract test of the auth service runs Compare.
package contracts

// SyncCommand is the command that writes the events of the module into a registry (named in every finding).
const SyncCommand = "go run github.com/ingogascher/go-service-kit/cmd/contracts sync <registry>"

// DefaultPublisher is the name of the auth service in the registry unless the project names another.
const DefaultPublisher = "auth-service"

// Sync writes schema, examples and counterexamples of every event of the module into the registry in dir (the
// directory with event-registry.yaml) and enters the event with the publisher. Consumers of an entry stay; other
// entries, comments and files stay as they are; a registry that already has the module's state is not changed. An
// event entered with another publisher, or a directory without registry, is an error and nothing is written.
func Sync(dir, publisher string) error {
	return nil // TODO 012 Phase 4 (S-042, S-043)
}

// Compare tells whether schema, examples and counterexamples of every event of the module in the registry in dir are
// those of the module; the error names the event, the file and SyncCommand.
func Compare(dir string) error {
	return nil // TODO 012 Phase 4 (S-044)
}
