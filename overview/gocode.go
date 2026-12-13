package overview

import (
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path"
	"sort"
	"strconv"
	"strings"
)

// goPackage is a Go package of the repository as its source files say (without type checking: the overview reads
// code that may not compile on its own, and never needs the module cache).
type goPackage struct {
	dir     string // relative to the root, slash-separated
	comment string
	files   []*ast.File
	imports []string
	strings []string
}

// gapNoComment stands where a package comment is missing.
const gapNoComment = "Lücke: kein Paketkommentar"

// readPackages reads every package below dir (dir itself included), skipping testdata/ and test files.
func readPackages(fsys fs.FS, dir string) (map[string]*goPackage, error) {
	pkgs := map[string]*goPackage{}
	if _, err := fs.Stat(fsys, dir); errors.Is(err, fs.ErrNotExist) {
		return pkgs, nil
	} else if err != nil {
		return nil, err
	}
	err := fs.WalkDir(fsys, dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == "testdata" {
				return fs.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return nil
		}
		return addFile(fsys, pkgs, p)
	})
	return pkgs, err
}

func addFile(fsys fs.FS, pkgs map[string]*goPackage, p string) error {
	src, err := fs.ReadFile(fsys, p)
	if err != nil {
		return err
	}
	f, err := parser.ParseFile(token.NewFileSet(), p, src, parser.ParseComments|parser.SkipObjectResolution)
	if err != nil {
		return err
	}
	dir := path.Dir(p)
	pkg := pkgs[dir]
	if pkg == nil {
		pkg = &goPackage{dir: dir}
		pkgs[dir] = pkg
	}
	pkg.files = append(pkg.files, f)
	if pkg.comment == "" && f.Doc != nil {
		pkg.comment = f.Doc.Text()
	}
	for _, imp := range f.Imports {
		pkg.imports = append(pkg.imports, unquote(imp.Path.Value))
	}
	ast.Inspect(f, func(n ast.Node) bool {
		if lit, ok := n.(*ast.BasicLit); ok && lit.Kind == token.STRING {
			pkg.strings = append(pkg.strings, unquote(lit.Value))
		}
		return true
	})
	return nil
}

func unquote(s string) string {
	if u, err := strconv.Unquote(s); err == nil {
		return u
	}
	return s
}

// packageComment is the comment of the package in dir: of the file named first that has one.
func packageComment(fsys fs.FS, dir string) string {
	pkgs, err := readPackages(fsys, dir)
	if err != nil || pkgs[dir] == nil {
		return ""
	}
	return pkgs[dir].comment
}

// sentence is the first sentence of a package comment without "Package x" or "Command x"; the gap without comment.
func sentence(comment string) string {
	text := strings.Join(strings.Fields(comment), " ")
	if text == "" {
		return gapNoComment
	}
	for _, prefix := range []string{"Package ", "Command "} {
		if rest, ok := strings.CutPrefix(text, prefix); ok {
			if _, after, found := strings.Cut(rest, " "); found {
				text = after
			}
			break
		}
	}
	if i := strings.Index(text, ". "); i >= 0 {
		text = text[:i+1]
	}
	return text
}

// importNames maps the name a file uses for an import to the import path.
func importNames(f *ast.File) map[string]string {
	names := map[string]string{}
	for _, imp := range f.Imports {
		p := unquote(imp.Path.Value)
		name := path.Base(p)
		if imp.Name != nil {
			name = imp.Name.Name
		}
		names[name] = p
	}
	return names
}

// subdirs are the names of the directories directly below dir, sorted.
func subdirs(fsys fs.FS, dir string) []string {
	entries, err := fs.ReadDir(fsys, dir)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() {
			out = append(out, e.Name())
		}
	}
	sort.Strings(out)
	return out
}

// modulePath is the module path of go.mod at the root.
func modulePath(fsys fs.FS) string {
	raw, err := fs.ReadFile(fsys, "go.mod")
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(raw), "\n") {
		if rest, ok := strings.CutPrefix(strings.TrimSpace(line), "module "); ok {
			return strings.TrimSpace(rest)
		}
	}
	return ""
}

// commandName is the name of the command under cmd/: the directory that has the package main of the repository.
// With several, the one named like the module wins, else the first.
func commandName(fsys fs.FS) string {
	dirs := subdirs(fsys, "cmd")
	module := path.Base(modulePath(fsys))
	for _, d := range dirs {
		if d == module {
			return d
		}
	}
	if len(dirs) > 0 {
		return dirs[0]
	}
	return module
}
