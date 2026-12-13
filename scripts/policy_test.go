package scripts_test

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Values of a project, assembled so that this file itself names none.
var (
	placeholder  = "<" + "projekt>"
	examplePath  = "/bei" + "spiel/identity"
	exampleName  = "bei" + "spiel-service"
	policyScript = filepath.Join("scripts", "policy.sh")
)

// worktreeCopy copies the working tree of the module repository (without .git and .cover) into a temporary directory.
func worktreeCopy(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		if d.IsDir() && (d.Name() == ".git" || d.Name() == ".cover") {
			return filepath.SkipDir
		}
		if d.IsDir() {
			return os.MkdirAll(filepath.Join(dir, rel), 0o750)
		}
		if !d.Type().IsRegular() {
			return nil
		}
		b, err := os.ReadFile(p) //nolint:gosec // G304: a file of the repository
		if err != nil {
			return err
		}
		info, _ := d.Info()
		return os.WriteFile(filepath.Join(dir, rel), b, info.Mode().Perm()) //nolint:gosec // G703: inside the test's temporary tree
	})
	if err != nil {
		t.Fatalf("given: copy: %v", err)
	}
	return dir
}

// 012 TC-006 — no values of a project in the module (S-010).
func TestTC012_006_NoValuesOfAProjectInTheModule(t *testing.T) {
	cases := []struct {
		name    string
		file    string // file changed ("" none)
		content string
		wantRed bool
	}{
		{"none (package gateway, command rabbitmq-setup, issuer auth-service)", "", "", false},
		{"comment with the project placeholder", "gateway/x.go", "package gateway\n\n// " + placeholder + " forwards\n", true},
		{"route of the example service in a Go file", "gateway/x.go", "package gateway\n\nconst p = \"" + examplePath + "\"\n", true},
		{"constant with the example service", "gateway/x.go", "package gateway\n\nconst s = \"" + exampleName + "\"\n", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: the working tree of the module repository, changed as in the case
			dir := worktreeCopy(t)
			if tc.file != "" {
				if err := os.WriteFile(filepath.Join(dir, tc.file), []byte(tc.content), 0o600); err != nil {
					t.Fatal(err)
				}
			}

			// when: the gate step policy runs
			cmd := exec.Command("sh", policyScript) //nolint:gosec // G204: the script of the repository
			cmd.Dir = dir
			out, err := cmd.CombinedOutput()

			// then
			if !tc.wantRed {
				if err != nil {
					t.Fatalf("red: %v\n%s", err, out)
				}
				return
			}
			found := strings.TrimSpace(strings.SplitN(tc.content, "\n", 4)[2])
			if err == nil || !strings.Contains(string(out), tc.file) || !strings.Contains(string(out), found) {
				t.Fatalf("error %v, want red naming %s and %q:\n%s", err, tc.file, found, out)
			}
		})
	}
}
