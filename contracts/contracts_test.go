package contracts_test

import (
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ingogascher/go-service-kit/auth/events"
	"github.com/ingogascher/go-service-kit/contracts"
)

const userChanged = events.UserChanged

// registryCopy is a copy of the registry fixture in a temporary directory.
func registryCopy(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS("testdata/registry")); err != nil {
		t.Fatalf("given: %v", err)
	}
	return dir
}

// write replaces a file of the registry.
func write(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil { //nolint:gosec // G703: inside the test's temporary tree
		t.Fatalf("given: %v", err)
	}
}

// snapshot is every file of the directory with its content.
func snapshot(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := fs.WalkDir(os.DirFS(dir), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(filepath.Join(dir, p)) //nolint:gosec // G304: inside the test's temporary tree
		out[p] = string(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// fixtureRegistry is the registry of the fixture with an entry of the user event appended.
func fixtureRegistry(t *testing.T, entry string) string {
	t.Helper()
	b, err := os.ReadFile("testdata/registry/event-registry.yaml")
	if err != nil {
		t.Fatal(err)
	}
	return string(b) + entry
}

// moduleFiles are the files of the module's events.
func moduleFiles(t *testing.T) map[string]string {
	t.Helper()
	out := map[string]string{}
	names, err := fs.Glob(events.Files, "*.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range names {
		b, err := fs.ReadFile(events.Files, n)
		if err != nil {
			t.Fatal(err)
		}
		out["events/"+n] = string(b)
	}
	return out
}

// 012 TC-032 — the command writes the event into the registry (S-042, S-043).
func TestTC012_032_SyncWritesTheEventIntoTheRegistry(t *testing.T) { //nolint:gocyclo // one table of cases, each with its own check
	cases := []struct {
		name      string
		given     func(t *testing.T, dir string)
		publisher string
		then      func(t *testing.T, dir string, before map[string]string, err error)
	}{
		{"unchanged, default", nil, contracts.DefaultPublisher, func(t *testing.T, dir string, before map[string]string, err error) {
			after := snapshot(t, dir)
			if err != nil {
				t.Fatalf("exit with error: %v", err)
			}
			for name, content := range moduleFiles(t) {
				if after[name] != content {
					t.Fatalf("%s missing or different", name)
				}
			}
			reg := after["event-registry.yaml"]
			if !strings.HasPrefix(reg, before["event-registry.yaml"][:strings.Index(before["event-registry.yaml"], "events:")]) ||
				!strings.Contains(reg, "  bestellung.angelegt.v1:\n    publisher: shop\n    consumers: [lager]   # das Lager reserviert die Ware\n") {
				t.Fatalf("comment or foreign entry changed:\n%s", reg)
			}
			if !strings.Contains(reg, userChanged+":\n    publisher: auth-service") {
				t.Fatalf("no entry with publisher auth-service:\n%s", reg)
			}
			if after["events/bestellung.angelegt.v1.schema.json"] != before["events/bestellung.angelegt.v1.schema.json"] {
				t.Fatal("foreign schema changed")
			}
		}},
		{"entry with publisher auth-service and consumer lager", func(t *testing.T, dir string) {
			write(t, dir, "event-registry.yaml", fixtureRegistry(t, "  "+userChanged+":\n    publisher: auth-service\n    consumers: [lager]\n"))
		}, contracts.DefaultPublisher, func(t *testing.T, dir string, _ map[string]string, err error) {
			if reg := snapshot(t, dir)["event-registry.yaml"]; err != nil || !strings.Contains(reg, userChanged+":\n    publisher: auth-service\n    consumers: [lager]") {
				t.Fatalf("error %v; consumers not kept:\n%s", err, reg)
			}
		}},
		{"module state already written", func(t *testing.T, dir string) {
			if err := contracts.Sync(dir, contracts.DefaultPublisher); err != nil {
				t.Fatalf("given: %v", err)
			}
		}, contracts.DefaultPublisher, func(t *testing.T, dir string, before map[string]string, err error) {
			if after := snapshot(t, dir); err != nil || !maps.Equal(after, before) {
				t.Fatalf("error %v; a file changed", err)
			}
		}},
		{"unchanged, publisher konto", nil, "konto", func(t *testing.T, dir string, _ map[string]string, err error) {
			if reg := snapshot(t, dir)["event-registry.yaml"]; err != nil || !strings.Contains(reg, userChanged+":\n    publisher: konto") {
				t.Fatalf("error %v; no entry with publisher konto:\n%s", err, reg)
			}
		}},
		{"entry with publisher konto, default", func(t *testing.T, dir string) {
			write(t, dir, "event-registry.yaml", fixtureRegistry(t, "  "+userChanged+":\n    publisher: konto\n    consumers: []\n"))
		}, contracts.DefaultPublisher, func(t *testing.T, dir string, before map[string]string, err error) {
			if err == nil || !strings.Contains(err.Error(), "konto") || !strings.Contains(err.Error(), "auth-service") {
				t.Fatalf("error %v, want one naming konto and auth-service", err)
			}
			if !maps.Equal(snapshot(t, dir), before) {
				t.Fatal("something was written")
			}
		}},
		{"without event-registry.yaml", func(t *testing.T, dir string) {
			if err := os.Remove(filepath.Join(dir, "event-registry.yaml")); err != nil {
				t.Fatal(err)
			}
		}, contracts.DefaultPublisher, func(t *testing.T, dir string, before map[string]string, err error) {
			if err == nil {
				t.Fatal("no error without registry")
			}
			if !maps.Equal(snapshot(t, dir), before) {
				t.Fatal("something was written")
			}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: a copy of the registry fixture, changed as in the case
			dir := registryCopy(t)
			if tc.given != nil {
				tc.given(t, dir)
			}
			before := snapshot(t, dir)

			// when: the command runs with the publisher of the case
			err := contracts.Sync(dir, tc.publisher)

			// then
			tc.then(t, dir, before, err)
		})
	}
}

// 012 TC-033 — a registry that differs from the module (S-044).
func TestTC012_033_RegistryDiffersFromTheModule(t *testing.T) {
	schema := "events/" + userChanged + ".schema.json"
	example := "events/" + userChanged + ".example.json"
	cases := []struct {
		name     string
		change   func(t *testing.T, dir string)
		wantName []string // nil: green
	}{
		{"none", func(*testing.T, string) {}, nil},
		{"one character of the schema changed", func(t *testing.T, dir string) {
			b, _ := os.ReadFile(filepath.Join(dir, schema)) //nolint:gosec // G304: inside the test's temporary tree
			write(t, dir, schema, strings.Replace(string(b), "Rolle", "Rollo", 1))
		}, []string{userChanged, schema, "contracts sync"}},
		{"an example deleted", func(t *testing.T, dir string) {
			if err := os.Remove(filepath.Join(dir, example)); err != nil {
				t.Fatal(err)
			}
		}, []string{userChanged, example, "contracts sync"}},
		{"entry and files of the event missing", func(t *testing.T, dir string) {
			write(t, dir, "event-registry.yaml", fixtureRegistry(t, ""))
			for name := range moduleFiles(t) {
				_ = os.Remove(filepath.Join(dir, name))
			}
		}, []string{userChanged, "contracts sync"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: the registry fixture after the command, changed as in the case
			dir := registryCopy(t)
			if err := contracts.Sync(dir, contracts.DefaultPublisher); err != nil {
				t.Fatalf("given: %v", err)
			}
			tc.change(t, dir)

			// when: the contract check against the module runs
			err := contracts.Compare(dir)

			// then
			if tc.wantName == nil {
				if err != nil {
					t.Fatalf("red: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("green, want red naming %v", tc.wantName)
			}
			for _, want := range tc.wantName {
				if !strings.Contains(err.Error(), want) {
					t.Fatalf("error %v, want one naming %s", err, want)
				}
			}
		})
	}
}
