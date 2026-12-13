package overview_test

import (
	"archive/zip"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ingogascher/go-service-kit/overview"
)

const (
	kitPath         = "github.com/ingogascher/go-service-kit"
	modsvcFixture   = "modsvc"
	authsvcFixture  = "authsvc"
	authSchema      = "testdata/auth-schema.json"
	authSchemaNotiz = "testdata/auth-schema-notiz.json"
)

// withModuleSource points the fixture at the module of this repository (replace), as a project that builds against
// a local copy would.
func withModuleSource(t *testing.T, root string) {
	t.Helper()
	moduleRoot, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	write(t, root, "go.mod", read(t, root, "go.mod")+"\nreplace "+kitPath+" => "+moduleRoot+"\n")
}

// generateWith writes the overview of the service with the schema; an error fails the test.
func generateWith(t *testing.T, root, schema string) {
	t.Helper()
	abs, err := filepath.Abs(schema)
	if err != nil {
		t.Fatal(err)
	}
	if err := overview.Generate(root, overview.Service, overview.Sources{Schema: abs}); err != nil {
		t.Fatalf("generate: %v", err)
	}
}

// 012 TC-037 — overview of a service with packages of the module (S-048, S-049).
func TestTC012_037_OverviewWithPackagesOfTheModule(t *testing.T) {
	slices := []string{"jwks", "login", "logout", "me", "password", "refresh", "usermanagement"}
	t.Run("own slice on messaging and jsonhttp of the module", func(t *testing.T) {
		// given: the fixture modsvc, its slice notes uses messaging and jsonhttp of the module
		root := fixture(t, modsvcFixture)
		withModuleSource(t, root)

		// when: the generator writes the overview of the service
		generate(t, root, overview.Service)

		// then
		cs := charts(section(read(t, root, readme), "Slices"))
		if !hasEdge(cs, "notes", "messaging", "") || !hasEdge(cs, "notes", "jsonhttp", "") {
			t.Errorf("no edges to the Go building blocks messaging and jsonhttp: %q", namedEdges(cs))
		}
	})
	t.Run("auth service of the module without own slices", func(t *testing.T) {
		// given: the fixture authsvc (auth service from the module, no slices of its own)
		root := fixture(t, authsvcFixture)
		withModuleSource(t, root)

		// when
		generateWith(t, root, authSchema)

		// then
		page := read(t, root, readme)
		for _, slice := range slices {
			block := details(page, slice)
			if block == "" || strings.Contains(block, "Lücke: kein Paketkommentar") {
				t.Errorf("slice %s missing or without purpose:\n%s", slice, block)
			}
		}
		if lines := linesWith(details(page, "usermanagement"), "POST /auth/users", "admin"); len(lines) == 0 {
			t.Errorf("route POST /auth/users without the role admin:\n%s", details(page, "usermanagement"))
		}
		if !strings.Contains(details(page, "usermanagement"), "auth.user_changed.v1") {
			t.Errorf("usermanagement without its event:\n%s", details(page, "usermanagement"))
		}
		if !strings.Contains(details(page, "login"), "sessions") {
			t.Errorf("login without its table sessions:\n%s", details(page, "login"))
		}
		model := read(t, root, dataModel)
		if !containsWord(model, "users") || !containsWord(model, "event_outbox") {
			t.Errorf("data model without the module's tables:\n%s", model)
		}
	})
	t.Run("as above, with the project migration notiz", func(t *testing.T) {
		// given: the fixture authsvc with the project migration notiz
		root := fixture(t, authsvcFixture)
		withModuleSource(t, root)
		write(t, root, "cmd/auth-service/migrations/0001_notiz.sql", "CREATE TABLE notiz (id bigserial PRIMARY KEY, text text NOT NULL);\n")

		// when
		generateWith(t, root, authSchemaNotiz)

		// then
		model := read(t, root, dataModel)
		if !containsWord(model, "notiz") || containsWord(model, "schema_migrations") || containsWord(model, "go_service_kit_migrations") {
			t.Errorf("data model not with notiz, or with the bookkeeping tables:\n%s", model)
		}
	})
}

// proxyVersion writes a version of the fixture module (testdata/kit, changed by change) into the module proxy dir.
func proxyVersion(t *testing.T, proxy, version string, change func(dir string)) {
	t.Helper()
	src := filepath.Join(t.TempDir(), "kit")
	copyTree(t, "testdata/kit", src)
	if change != nil {
		change(src)
	}
	dir := filepath.Join(proxy, kitPath, "@v")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	mod, err := os.ReadFile(filepath.Join(src, "go.mod")) //nolint:gosec // G304: inside the test's temporary tree
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		version + ".info": `{"Version":"` + version + `","Time":"2026-12-13T00:00:00Z"}`,
		version + ".mod":  string(mod),
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	list, _ := os.ReadFile(filepath.Join(dir, "list")) //nolint:gosec // G304: inside the test's temporary tree
	if err := os.WriteFile(filepath.Join(dir, "list"), append(list, []byte(version+"\n")...), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := os.Create(filepath.Join(dir, version+".zip")) //nolint:gosec // G304: inside the test's temporary tree
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(out)
	err = filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		w, err := zw.Create(kitPath + "@" + version + "/" + filepath.ToSlash(rel))
		if err != nil {
			return err
		}
		b, err := os.ReadFile(p) //nolint:gosec // G304: inside the test's temporary tree
		if err != nil {
			return err
		}
		_, err = w.Write(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
}

// useVersion lets the fixture require the version of the fixture module and downloads it from the local proxy.
func useVersion(t *testing.T, root, version string) {
	t.Helper()
	write(t, root, "go.mod", "module authsvc\n\ngo 1.27.5\n\nrequire "+kitPath+" "+version+"\n")
	cmd := exec.Command("go", "mod", "download", kitPath+"@"+version) //nolint:gosec,noctx // G204: the fixture module of the test
	cmd.Dir = root
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("given: go mod download: %v\n%s", err, out)
	}
}

// localProxy sets up the environment of the go command for a module proxy in a directory, without network, with its
// own module cache (cleaned after the test).
func localProxy(t *testing.T) string {
	t.Helper()
	proxy := t.TempDir()
	cache := t.TempDir()
	t.Setenv("GOPROXY", "file://"+proxy)
	t.Setenv("GOSUMDB", "off")
	t.Setenv("GOFLAGS", "-mod=mod")
	t.Setenv("GOMODCACHE", cache)
	t.Cleanup(func() { _ = exec.Command("go", "clean", "-modcache").Run() })
	return proxy
}

// 012 TC-038 — a new module version makes the overview stale only if it changes what it shows (S-051).
func TestTC012_038_NewModuleVersionStaleOnlyIfShownChanges(t *testing.T) {
	cases := []struct {
		name     string
		change   func(dir string)
		wantFile string // "" green
	}{
		{"new route in the auth part", func(dir string) {
			replaceIn(t, dir, "auth/app.go", "\t}\n}\n\n// Main", "\t\t{Pattern: \"GET /auth/me\", Roles: []tokencheck.Role{tokencheck.RoleAdmin}, Handler: http.NotFoundHandler()},\n\t}\n}\n\n// Main")
		}, readme},
		{"new migration", func(dir string) {
			write(t, dir, "auth/internal/shared/db/migrations/0002_sessions.sql", "CREATE TABLE sessions (id uuid PRIMARY KEY);\n")
		}, dataModel},
		{"comment in a function changed", func(dir string) {
			replaceIn(t, dir, "auth/app.go", "// The routes are served here.", "// The routes of the auth part are served here.")
		}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: the checked-in overview of the auth service in the fixture with v0.0.1 of the fixture module; a new
			// version v0.0.2 with the change of the case, served by a local module proxy and required by the fixture
			proxy := localProxy(t)
			proxyVersion(t, proxy, "v0.0.1", nil)
			proxyVersion(t, proxy, "v0.0.2", tc.change)
			root := fixture(t, authsvcFixture)
			useVersion(t, root, "v0.0.1")
			generateWith(t, root, authSchema)
			useVersion(t, root, "v0.0.2")

			// when: the check of the overview runs
			_, err := overview.Check(root, overview.Service, overview.Sources{})

			// then
			if tc.wantFile == "" {
				if err != nil {
					t.Fatalf("stale: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), filepath.Base(tc.wantFile)) || !strings.Contains(err.Error(), "make docs") {
				t.Fatalf("error %v, want one naming %s and make docs", err, tc.wantFile)
			}
		})
	}
}

// 012 TC-050 — packages of the module count under "Go-Bausteine" in the coverage report (S-076).
func TestTC012_050_ModulePackagesCountAsGoBuildingBlocks(t *testing.T) {
	cases := []struct {
		name    string
		file    string
		wantRow string
	}{
		{"messaging of the module", kitPath + "/messaging/client.go", "Go-Bausteine"},
		{"a slice of the auth part of the module", kitPath + "/auth/internal/features/login/login.go", "Go-Bausteine"},
		{"internal/shared/db of the service", "shop/internal/shared/db/db.go", "gemeinsam"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: coverage data of a run that went through the package of the case (one of two statements covered)
			dir := t.TempDir()
			write(t, dir, "service.out", "mode: set\n"+tc.file+":1.1,2.2 1 1\n"+tc.file+":3.1,4.2 1 0\n")

			// when: the generator writes the start page of the coverage report
			if err := overview.CoverageReport(dir); err != nil {
				t.Fatalf("report: %v", err)
			}

			// then
			if got := slicesTSV(t, dir); got[tc.wantRow] != "50.0" {
				t.Fatalf("rows %v, want %s with 50.0", got, tc.wantRow)
			}
		})
	}
}
