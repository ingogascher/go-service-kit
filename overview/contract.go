package overview

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"sort"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/ingogascher/go-service-kit/rabbitmqsetup"
)

// The contract repository inside a service (schemas/) and inside the umbrella (a submodule), as the contract template
// lays it out.
const (
	contractDir  = "schemas/schemas"
	registryFile = "event-registry.yaml"
)

// httpMethods are the keys of a path item that are operations.
var httpMethods = map[string]bool{
	"get": true, "put": true, "post": true, "delete": true, "options": true, "head": true, "patch": true, "trace": true,
}

// operation is an operation of an OpenAPI contract.
type operation struct {
	Summary     string `yaml:"summary"`
	Description string `yaml:"description"`
}

// descriptions are the descriptions of the operations of the service's OpenAPI contract by "METHOD /path".
func descriptions(fsys fs.FS, service string) map[string]string {
	out := map[string]string{}
	raw, err := fs.ReadFile(fsys, path.Join(contractDir, "http", service+".openapi.yaml"))
	if err != nil {
		return out
	}
	// A path item holds more than operations (parameters, servers, …): decode only the operations.
	var doc struct {
		Paths map[string]map[string]yaml.Node `yaml:"paths"`
	}
	if yaml.Unmarshal(raw, &doc) != nil {
		return out
	}
	for p, item := range doc.Paths {
		for method, node := range item {
			var op operation
			if !httpMethods[method] || node.Decode(&op) != nil {
				continue
			}
			text := op.Summary
			if text == "" {
				text = op.Description
			}
			out[strings.ToUpper(method)+" "+p] = strings.Join(strings.Fields(text), " ")
		}
	}
	return out
}

// readRegistry reads the event registry of the contract (per event its publisher and consumers) the way the RabbitMQ
// setup reads it. Without the file there are no events; a registry that does not parse is an error.
func readRegistry(fsys fs.FS, file string) (rabbitmqsetup.Registry, error) {
	raw, err := fs.ReadFile(fsys, file)
	if errors.Is(err, fs.ErrNotExist) {
		return rabbitmqsetup.Registry{}, nil
	}
	if err != nil {
		return rabbitmqsetup.Registry{}, err
	}
	r, err := rabbitmqsetup.ParseRegistry(raw)
	if err != nil {
		return rabbitmqsetup.Registry{}, fmt.Errorf("%s: %w", file, err)
	}
	return r, nil
}

// eventUse is an event a service sends or receives.
type eventUse struct {
	name   string
	sent   bool
	fields []field // from the schema of the contract
	schema bool    // the contract has a schema for the event
}

func (e eventUse) direction() string {
	if e.sent {
		return "gesendet"
	}
	return "empfangen"
}

// eventsOf are the events the service sends and receives, by name.
func eventsOf(r rabbitmqsetup.Registry, service string) []eventUse {
	var out []eventUse
	for _, name := range sortedKeys(r.Events) {
		e := r.Events[name]
		if e.Publisher == service {
			out = append(out, eventUse{name: name, sent: true})
		}
		for _, c := range e.Consumers {
			if c == service {
				out = append(out, eventUse{name: name})
				break
			}
		}
	}
	return out
}

// field is a field of an event schema.
type field struct {
	name, typ string
	required  bool
}

// eventFields are the top-level fields of the event's JSON schema; ok is false without schema.
func eventFields(fsys fs.FS, event string) ([]field, bool) {
	raw, err := fs.ReadFile(fsys, path.Join(contractDir, "events", event+".schema.json"))
	if err != nil {
		return nil, false
	}
	var schema struct {
		Required   []string `json:"required"`
		Properties map[string]struct {
			Type   any    `json:"type"`
			Format string `json:"format"`
			Ref    string `json:"$ref"`
		} `json:"properties"`
	}
	if json.Unmarshal(raw, &schema) != nil {
		return nil, false
	}
	required := map[string]bool{}
	for _, r := range schema.Required {
		required[r] = true
	}
	var out []field
	for _, name := range sortedKeys(schema.Properties) {
		p := schema.Properties[name]
		typ := typeText(p.Type)
		if p.Format != "" {
			typ += " (" + p.Format + ")"
		}
		if p.Ref != "" && typ == "" {
			typ = p.Ref
		}
		out = append(out, field{name: name, typ: typ, required: required[name]})
	}
	return out, true
}

// typeText is the JSON schema type: a name or a list of names.
func typeText(t any) string {
	switch v := t.(type) {
	case string:
		return v
	case []any:
		var names []string
		for _, n := range v {
			if s, ok := n.(string); ok {
				names = append(names, s)
			}
		}
		sort.Strings(names)
		return strings.Join(names, " | ")
	}
	return ""
}
