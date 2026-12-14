// Package contracttest checks requests, responses and log lines against the contract repository, mounted as the
// submodule schemas/ of the service (OpenAPI 3.1 under schemas/http/, the log contract under schemas/logs/). Test
// support only (make test-contract): production code never imports it.
package contracttest

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"go.yaml.in/yaml/v3"
)

var methods = []string{"get", "put", "post", "delete", "patch", "head", "options"}

// SchemasDir finds the contract repository: the first directory schemas/ upward from the working directory that
// holds schemas/logs/log-entry.v1.schema.json.
func SchemasDir(t testing.TB) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		candidate := filepath.Join(dir, "schemas")
		if _, err := os.Stat(filepath.Join(candidate, "schemas", "logs", "log-entry.v1.schema.json")); err == nil {
			return candidate
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("contract repository schemas/ not found above the working directory")
		}
		dir = parent
	}
}

// API is the OpenAPI contract of one provider.
type API struct {
	url      string
	doc      map[string]any
	compiler *jsonschema.Compiler
}

// LoadAPI loads schemas/http/<name>.openapi.yaml of the contract repository.
func LoadAPI(t testing.TB, name string) *API {
	t.Helper()
	dir, err := os.OpenRoot(filepath.Join(SchemasDir(t), "schemas", "http"))
	if err != nil {
		t.Fatalf("contract %s: %v", name, err)
	}
	defer func() { _ = dir.Close() }()
	raw, err := dir.ReadFile(name + ".openapi.yaml")
	if err != nil {
		t.Fatalf("contract %s: %v", name, err)
	}
	var doc map[string]any
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("contract %s: %v", name, err)
	}
	asJSON, err := json.Marshal(doc)
	if err != nil {
		t.Fatalf("contract %s: %v", name, err)
	}
	value, err := jsonschema.UnmarshalJSON(bytes.NewReader(asJSON))
	if err != nil {
		t.Fatalf("contract %s: %v", name, err)
	}
	api := &API{url: "file:///contract/" + name + ".openapi.json", compiler: jsonschema.NewCompiler()}
	api.compiler.AssertFormat()
	if err := api.compiler.AddResource(api.url, value); err != nil {
		t.Fatalf("contract %s: %v", name, err)
	}
	if err := json.Unmarshal(asJSON, &api.doc); err != nil {
		t.Fatalf("contract %s: %v", name, err)
	}
	return api
}

// Routes lists every operation of the contract as "METHOD /path/{param}".
func (a *API) Routes() []string {
	var out []string
	paths, _ := a.doc["paths"].(map[string]any)
	for path, item := range paths {
		ops, _ := item.(map[string]any)
		for _, m := range methods {
			if _, ok := ops[m]; ok {
				out = append(out, strings.ToUpper(m)+" "+path)
			}
		}
	}
	sort.Strings(out)
	return out
}

// RequireRoutes fails for every route of the service that has no operation in the contract.
func (a *API) RequireRoutes(t testing.TB, routes ...string) {
	t.Helper()
	known := map[string]bool{}
	for _, r := range a.Routes() {
		known[r] = true
	}
	for _, r := range routes {
		if !known[r] {
			t.Errorf("route %q has no contract", r)
		}
	}
}

func pointer(parts ...string) string {
	var b strings.Builder
	for _, p := range parts {
		b.WriteString("/")
		b.WriteString(strings.ReplaceAll(strings.ReplaceAll(p, "~", "~0"), "/", "~1"))
	}
	return b.String()
}

func (a *API) operation(route string) (method, path string, op map[string]any, ok bool) {
	method, path, found := strings.Cut(route, " ")
	if !found {
		return "", "", nil, false
	}
	paths, _ := a.doc["paths"].(map[string]any)
	item, _ := paths[path].(map[string]any)
	op, ok = item[strings.ToLower(method)].(map[string]any)
	return strings.ToLower(method), path, op, ok
}

func (a *API) validate(t testing.TB, ptr string, body []byte, what string) {
	t.Helper()
	schema, err := a.compiler.Compile(a.url + "#" + ptr)
	if err != nil {
		t.Errorf("%s: schema %s: %v", what, ptr, err)
		return
	}
	value, err := jsonschema.UnmarshalJSON(bytes.NewReader(body))
	if err != nil {
		t.Errorf("%s: body is not JSON: %v (%q)", what, err, body)
		return
	}
	if err := schema.Validate(value); err != nil {
		t.Errorf("%s: %v", what, err)
	}
}

// CheckResponse checks a response of the route ("METHOD /path/{param}") against the contract: the status must be
// listed, a JSON body must match its schema, a status without content must come with an empty body.
func (a *API) CheckResponse(t testing.TB, route string, status int, body []byte) {
	t.Helper()
	what := fmt.Sprintf("response %d of %s", status, route)
	response, at, ok := a.contractResponse(t, route, status, what)
	if !ok {
		return
	}
	content, _ := response["content"].(map[string]any)
	if _, hasJSON := content["application/json"]; !hasJSON {
		if len(bytes.TrimSpace(body)) > 0 {
			t.Errorf("%s: contract has no body, got %q", what, body)
		}
		return
	}
	a.validate(t, pointer(append(at, "content", "application/json", "schema")...), body, what)
}

// contractResponse looks up the response of the route ("METHOD /path/{param}") for the status in the contract and
// resolves a $ref; it reports a missing route, an unlisted status or an unresolvable $ref and then returns false.
func (a *API) contractResponse(t testing.TB, route string, status int, what string) (map[string]any, []string, bool) {
	t.Helper()
	method, path, op, ok := a.operation(route)
	if !ok {
		t.Errorf("%s: route has no contract", what)
		return nil, nil, false
	}
	responses, _ := op["responses"].(map[string]any)
	response, ok := responses[strconv.Itoa(status)].(map[string]any)
	if !ok {
		t.Errorf("%s: status not in the contract", what)
		return nil, nil, false
	}
	at := []string{"paths", path, method, "responses", strconv.Itoa(status)}
	response, at, ok = a.resolveResponse(response, at)
	if !ok {
		t.Errorf("%s: unresolvable $ref %v", what, response["$ref"])
		return nil, nil, false
	}
	return response, at, true
}

// resolveResponse follows a $ref of a response to components/responses; it returns the response and the path of
// its location in the contract.
func (a *API) resolveResponse(response map[string]any, at []string) (map[string]any, []string, bool) {
	ref, isRef := response["$ref"].(string)
	if !isRef {
		return response, at, true
	}
	name, found := strings.CutPrefix(ref, "#/components/responses/")
	if !found {
		return response, at, false
	}
	components, _ := a.doc["components"].(map[string]any)
	shared, _ := components["responses"].(map[string]any)
	target, ok := shared[name].(map[string]any)
	if !ok {
		return response, at, false
	}
	return target, []string{"components", "responses", name}, true
}

// CheckRequest checks a request body of the route against the contract.
func (a *API) CheckRequest(t testing.TB, route string, body []byte) {
	t.Helper()
	what := "request of " + route
	method, path, op, ok := a.operation(route)
	if !ok {
		t.Errorf("%s: route has no contract", what)
		return
	}
	_, hasBody := op["requestBody"].(map[string]any)
	if !hasBody {
		if len(bytes.TrimSpace(body)) > 0 {
			t.Errorf("%s: contract has no body, got %q", what, body)
		}
		return
	}
	a.validate(t, pointer("paths", path, method, "requestBody", "content", "application/json", "schema"), body, what)
}

// Logs is the log contract (schemas/logs/log-entry.v1.schema.json).
type Logs struct{ schema *jsonschema.Schema }

// LoadLogs loads the log contract.
func LoadLogs(t testing.TB) *Logs {
	t.Helper()
	path := filepath.Join(SchemasDir(t), "schemas", "logs", "log-entry.v1.schema.json")
	c := jsonschema.NewCompiler()
	c.AssertFormat()
	schema, err := c.Compile(path)
	if err != nil {
		t.Fatalf("log contract: %v", err)
	}
	return &Logs{schema: schema}
}

// CheckLines checks every line of the log output against the log contract; at least one line is expected.
func (l *Logs) CheckLines(t testing.TB, output []byte) {
	t.Helper()
	lines := bytes.Split(bytes.TrimSpace(output), []byte("\n"))
	if len(lines) == 0 || len(lines[0]) == 0 {
		t.Error("no log line")
		return
	}
	for _, line := range lines {
		value, err := jsonschema.UnmarshalJSON(bytes.NewReader(line))
		if err != nil {
			t.Errorf("log line is not JSON: %q", line)
			continue
		}
		if err := l.schema.Validate(value); err != nil {
			t.Errorf("log line %s: %v", line, err)
		}
	}
}
