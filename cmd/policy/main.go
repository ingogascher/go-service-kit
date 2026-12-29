// Command policy checks the rules for the database in the Go code of a module: every access goes through the ORM (GORM),
// without SQL as text and without anything only one database knows, and only repositories build queries and know the
// table classes. It checks the module in the working directory, test files included, and prints a line per violation:
//
//	auth/internal/features/login/names.go:12: SQL als Text …
//
// A repository is a file repository.go or *_repository.go, a migration a file migrations.go or one in a directory
// migrations. An exception stands at the end of its line with its reason: // policy: allow — <reason>
//
// A Go service with the module runs it in its own gate: go run github.com/ingogascher/go-service-kit/cmd/policy
package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"

	"golang.org/x/tools/go/packages"
)

func main() {
	found, err := check(os.Stdout)
	switch {
	case err != nil:
		_, _ = fmt.Fprintln(os.Stderr, "policy:", err)
		os.Exit(2)
	case found:
		_, _ = fmt.Fprintln(os.Stderr, "policy: Datenbank nur über das ORM und nur in Repositories; Ausnahme am Zeilenende: // policy: allow — <Grund>")
		os.Exit(1)
	}
}

// check writes the violations in the module of the working directory to out and tells whether there are any.
func check(out io.Writer) (bool, error) {
	root, err := os.Getwd()
	if err != nil {
		return false, err
	}
	pkgs, err := packages.Load(&packages.Config{
		Mode: packages.LoadSyntax, Tests: true, BuildFlags: []string{"-trimpath", "-tags=integration"},
	}, "./...")
	if err != nil {
		return false, err
	}
	var violations []violation
	for _, pkg := range pkgs {
		if len(pkg.Errors) > 0 {
			return false, fmt.Errorf("der Code kompiliert nicht: %w", pkg.Errors[0])
		}
		for _, file := range pkg.Syntax {
			name, err := filepath.Rel(root, pkg.Fset.File(file.Pos()).Name())
			if err != nil {
				return false, err
			}
			if filepath.IsLocal(name) { // the main package of a test binary lies in the build cache
				violations = append(violations, checkFile(pkg, file, filepath.ToSlash(name))...)
			}
		}
	}
	if len(pkgs) == 0 {
		return false, errors.New("kein Go-Paket gefunden")
	}
	slices.SortFunc(violations, violation.compare)
	violations = slices.Compact(violations) // a package is loaded again with its tests
	for _, v := range violations {
		if _, err := fmt.Fprintf(out, "%s:%d: %s\n", v.file, v.line, v.problem); err != nil {
			return false, err
		}
	}
	return len(violations) > 0, nil
}
