package contracttest

import (
	"bytes"
	"io/fs"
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
	files  fs.FS
	schema *jsonschema.Schema
}

// LoadEvent loads the schema of the event from the contract repository.
func LoadEvent(t testing.TB, name string) *EventSchema {
	t.Helper()
	return LoadEventFS(t, os.DirFS(filepath.Join(SchemasDir(t), "schemas", "events")), name)
}

// LoadEventFS loads the schema of the event from the files of fsys (schema, examples and counterexamples at the root,
// e.g. the embedded events of a module).
func LoadEventFS(t testing.TB, fsys fs.FS, name string) *EventSchema {
	t.Helper()
	file := name + ".schema.json"
	raw, err := fs.ReadFile(fsys, file)
	if err != nil {
		t.Fatalf("event contract %s: %v", name, err)
	}
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("event contract %s: %v", name, err)
	}
	c := jsonschema.NewCompiler()
	c.AssertFormat()
	if err := c.AddResource(file, doc); err != nil {
		t.Fatalf("event contract %s: %v", name, err)
	}
	schema, err := c.Compile(file)
	if err != nil {
		t.Fatalf("event contract %s: %v", name, err)
	}
	return &EventSchema{name: name, files: fsys, schema: schema}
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
	return e.read(t, e.name+".example*.json")
}

// Counterexamples are the counterexamples of the event by reason (<name>.counterexample-<reason>.json).
func (e *EventSchema) Counterexamples(t testing.TB) map[string][]byte {
	t.Helper()
	out := map[string][]byte{}
	for file, body := range e.read(t, e.name+".counterexample-*.json") {
		out[strings.TrimSuffix(strings.TrimPrefix(file, e.name+".counterexample-"), ".json")] = body
	}
	return out
}

func (e *EventSchema) read(t testing.TB, pattern string) map[string][]byte {
	t.Helper()
	names, err := fs.Glob(e.files, pattern)
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(names)
	out := map[string][]byte{}
	for _, n := range names {
		body, err := fs.ReadFile(e.files, n)
		if err != nil {
			t.Fatal(err)
		}
		out[n] = body
	}
	return out
}
