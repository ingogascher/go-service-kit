package overview

import (
	"go/ast"
	"go/token"
	"strings"
)

// sliceEvents are the events of the service a slice sends or receives: those whose name is a string of its own
// packages, and those of the functions and methods of a shared package it imports that it calls (a selector call
// x.Name(…), matched by name — a method called through a variable needs no type resolution).
//
// Limit: one level. A shared package reached only through another shared package adds no events; the template has
// no such chain.
func sliceEvents(own []*goPackage, internal map[string]*goPackage, module string, events []eventUse) []eventUse {
	strs := map[string]bool{}
	for _, pkg := range own {
		for _, s := range pkg.strings {
			strs[s] = true
		}
	}
	called := selectorCalls(own)
	for _, shared := range directShared(own, internal, module) {
		funcs := readFunctions(shared)
		for name := range called {
			for _, s := range funcs.reachableStrings(name) {
				strs[s] = true
			}
		}
	}
	var out []eventUse
	for _, e := range events {
		if strs[e.name] {
			out = append(out, e)
		}
	}
	return out
}

// directShared are the shared packages of the service the packages import, each once.
func directShared(pkgs []*goPackage, internal map[string]*goPackage, module string) []*goPackage {
	seen := map[string]bool{}
	var out []*goPackage
	for _, pkg := range pkgs {
		for _, imp := range pkg.imports {
			dir, ok := strings.CutPrefix(imp, module+"/")
			if ok && isShared(dir) && internal[dir] != nil && !seen[dir] {
				seen[dir] = true
				out = append(out, internal[dir])
			}
		}
	}
	return out
}

// selectorCalls are the names of the selector calls x.Name(…) in the packages.
func selectorCalls(pkgs []*goPackage) map[string]bool {
	names := map[string]bool{}
	for _, pkg := range pkgs {
		for _, f := range pkg.files {
			ast.Inspect(f, func(n ast.Node) bool {
				if call, ok := n.(*ast.CallExpr); ok {
					if sel, ok := call.Fun.(*ast.SelectorExpr); ok {
						names[sel.Sel.Name] = true
					}
				}
				return true
			})
		}
	}
	return names
}

// functions are the functions and methods of a package by name: the strings each uses (the literals of its body and
// the values of the package-level constants and variables it names) and the names it refers to — a call f(…) or x.f(…)
// as well as a function value passed on (x.f), so a function handed to another one still counts as reached.
type functions struct {
	strings map[string][]string
	calls   map[string][]string
}

func readFunctions(pkg *goPackage) functions {
	values := packageValues(pkg)
	own := map[string][]string{}
	calls := map[string][]string{}
	for _, f := range pkg.files {
		for _, decl := range f.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			name := fn.Name.Name
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				switch x := n.(type) {
				case *ast.BasicLit:
					if x.Kind == token.STRING {
						own[name] = append(own[name], unquote(x.Value))
					}
				case *ast.Ident:
					own[name] = append(own[name], values[x.Name]...)
					calls[name] = append(calls[name], x.Name)
				}
				return true
			})
		}
	}
	return functions{strings: own, calls: calls}
}

// reachableStrings are the strings of the function and of the functions of the package it refers to, in turn.
func (f functions) reachableStrings(start string) []string {
	seen := map[string]bool{}
	var out []string
	queue := []string{start}
	for len(queue) > 0 {
		name := queue[0]
		queue = queue[1:]
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		out = append(out, f.strings[name]...)
		queue = append(queue, f.calls[name]...)
	}
	return out
}

// packageValues maps the package-level constants and variables of the package to the string literals of their values.
func packageValues(pkg *goPackage) map[string][]string {
	values := map[string][]string{}
	for _, f := range pkg.files {
		for _, decl := range f.Decls {
			gen, ok := decl.(*ast.GenDecl)
			if !ok || (gen.Tok != token.CONST && gen.Tok != token.VAR) {
				continue
			}
			for _, spec := range gen.Specs {
				vs := spec.(*ast.ValueSpec)
				for i, n := range vs.Names {
					if i < len(vs.Values) {
						values[n.Name] = stringLiterals(vs.Values[i])
					}
				}
			}
		}
	}
	return values
}

func stringLiterals(n ast.Node) []string {
	var out []string
	ast.Inspect(n, func(n ast.Node) bool {
		if lit, ok := n.(*ast.BasicLit); ok && lit.Kind == token.STRING {
			out = append(out, unquote(lit.Value))
		}
		return true
	})
	return out
}
