package contracttest

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

// EventSchema is the schema of one event of the contract repository (schemas/events/<name>.schema.json) with its
// examples and counterexamples.
type EventSchema struct {
	name   string
	dir    string
	schema *jsonschema.Schema
}

// LoadEvent loads the schema of the event.
func LoadEvent(t testing.TB, name string) *EventSchema {
	t.Helper()
	dir := filepath.Join(SchemasDir(t), "schemas", "events")
	c := jsonschema.NewCompiler()
	c.AssertFormat()
	schema, err := c.Compile(filepath.Join(dir, name+".schema.json"))
	if err != nil {
		t.Fatalf("event contract %s: %v", name, err)
	}
	return &EventSchema{name: name, dir: dir, schema: schema}
}

// Valid tells whether the body follows the schema; the error says why not.
func (e *EventSchema) Valid(body []byte) error {
	value, err := jsonschema.UnmarshalJSON(strings.NewReader(string(body)))
	if err != nil {
		return err
	}
	return e.schema.Validate(value)
}

// Examples are the examples of the event by file name (<name>.example*.json).
func (e *EventSchema) Examples(t testing.TB) map[string][]byte {
	t.Helper()
	return e.files(t, e.name+".example*.json")
}

// Counterexamples are the counterexamples of the event by reason (<name>.counterexample-<reason>.json).
func (e *EventSchema) Counterexamples(t testing.TB) map[string][]byte {
	t.Helper()
	out := map[string][]byte{}
	for file, body := range e.files(t, e.name+".counterexample-*.json") {
		out[strings.TrimSuffix(strings.TrimPrefix(file, e.name+".counterexample-"), ".json")] = body
	}
	return out
}

func (e *EventSchema) files(t testing.TB, pattern string) map[string][]byte {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(e.dir, pattern))
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(paths)
	out := map[string][]byte{}
	for _, p := range paths {
		body, err := os.ReadFile(p) //nolint:gosec // G304: a file of the contract repository
		if err != nil {
			t.Fatal(err)
		}
		out[filepath.Base(p)] = body
	}
	return out
}
