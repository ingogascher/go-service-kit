package overview_test

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/ingogascher/go-service-kit/overview"
)

// TC-003 — the check is green for a current overview and for a repository without a checked-in overview (S-002,
// S-003).
func TestCheckGreen(t *testing.T) {
	cases := []struct {
		name      string
		generated bool
		wantHint  bool
	}{
		{"overview current", true, false},
		{"nothing checked in under docs/overview/", false, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: the fixture service in the state of the case
			root := fixture(t, shopFixture)
			if tc.generated {
				generate(t, root, overview.Service)
			}

			// when
			hint, err := overview.Check(root, overview.Service, overview.Sources{})

			// then
			if err != nil {
				t.Fatalf("red: %v", err)
			}
			if tc.wantHint != strings.Contains(hint, "make docs") {
				t.Errorf("hint %q, want a hint on make docs: %v", hint, tc.wantHint)
			}
			if !tc.wantHint && hint != "" {
				t.Errorf("hint %q, want none", hint)
			}
		})
	}
}

// TC-004 — the check of the data model compares a checksum of the migrations, without a database (S-005).
func TestCheckDataModelWithoutDatabase(t *testing.T) {
	migrations := "internal/shared/db/migrations"
	cases := []struct {
		name    string
		change  func(t *testing.T, root string)
		wantRed bool
	}{
		{"no change", func(*testing.T, string) {}, false},
		{"a migration changed", func(t *testing.T, root string) {
			replaceIn(t, root, migrations+"/0001_users.sql", "name text NOT NULL", "name text NOT NULL,\n    mail text")
		}, true},
		{"a migration added", func(t *testing.T, root string) {
			write(t, root, migrations+"/0003_orders.sql", "CREATE TABLE IF NOT EXISTS orders (id uuid PRIMARY KEY);\n")
		}, true},
		{"a migration removed", func(t *testing.T, root string) {
			if err := os.Remove(filepath.Join(root, migrations, "0002_sessions.sql")); err != nil {
				t.Fatal(err)
			}
		}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: the fixture service with migrations and its generated data model; no database configured
			t.Setenv("DATABASE_URL", "")
			t.Setenv("TEST_DATABASE_URL", "")
			root := fixture(t, shopFixture)
			generate(t, root, overview.Service)
			tc.change(t, root)

			// when
			_, err := overview.Check(root, overview.Service, overview.Sources{})

			// then
			if !tc.wantRed && err != nil {
				t.Fatalf("red: %v", err)
			}
			if tc.wantRed && (err == nil || !strings.Contains(err.Error(), "datenmodell")) {
				t.Fatalf("error %v, want red naming the data model", err)
			}
		})
	}
}

// TC-040 — a submodule that is not checked out stops generating and checking with a hint on
// `git submodule update --init` (S-001).
func TestSubmoduleNotCheckedOut(t *testing.T) {
	cases := []struct {
		name string
		run  func(root string, src overview.Sources) error
	}{
		{"generate", func(root string, src overview.Sources) error { return overview.Generate(root, overview.Umbrella, src) }},
		{"check", func(root string, src overview.Sources) error {
			_, err := overview.Check(root, overview.Umbrella, src)
			return err
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: the fixture umbrella whose submodule modules/service-a is an empty directory
			root := fixture(t, umbrellaRoot)
			copyTree(t, filepath.Join("testdata", plainFixture), filepath.Join(root, "modules/service-b"))
			copyTree(t, filepath.Join("testdata", gatewayFixture), filepath.Join(root, "modules/gateway"))
			if err := os.MkdirAll(filepath.Join(root, "modules/service-a"), 0o750); err != nil {
				t.Fatal(err)
			}
			before := snapshot(t, root)

			// when
			err := tc.run(root, sourcesOf(t, root, overview.Umbrella))

			// then
			if err == nil || !strings.Contains(err.Error(), "git submodule update --init") {
				t.Fatalf("error %v, want a stop with the hint on git submodule update --init", err)
			}
			if after := snapshot(t, root); !reflect.DeepEqual(before, after) {
				t.Errorf("files under docs/overview/ changed: %v", keys(after))
			}
		})
	}
}

func keys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
