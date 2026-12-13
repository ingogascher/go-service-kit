package overview

import (
	"go/ast"
	"io/fs"

	"github.com/ingogascher/go-service-kit/tokencheck"
)

// projectRoles is the role set of the project of an auth service of the module, as far as the source shows it.
type projectRoles struct {
	roles []tokencheck.Role
	read  bool // false: the overview cannot tell the set (routes with it: "Lücke: Rollen nicht lesbar")
}

// projectRoleSet reads the role set the command of an auth service of the module gives the module: the one literal
// auth.Options{…} under cmd/<command> (e.g. in cmd/<command>/project). Without the field Roles, or with no roles in it,
// it is the predefined set; a readable Roles value is that set. Not read: no such literal or more than one, a Roles
// value the overview cannot evaluate, or an assignment to a field Roles (the literal would not be the whole story).
func projectRoleSet(fsys fs.FS, command string) *projectRoles {
	found := findOptionsLiterals(fsys, command)
	if len(found.literals) != 1 || found.assigned {
		return &projectRoles{}
	}
	return rolesOfOptions(found.literals[0], found.locals[0])
}

// optionsLiterals are the auth.Options literals under a command, with the names readable in their declaration, and
// whether a field Roles is assigned anywhere.
type optionsLiterals struct {
	literals []*ast.CompositeLit
	locals   []map[string]ast.Expr
	assigned bool
}

func findOptionsLiterals(fsys fs.FS, command string) optionsLiterals {
	var out optionsLiterals
	pkgs, _ := readPackages(fsys, "cmd/"+command)
	for _, dir := range sortedKeys(pkgs) {
		globals := packageDefinitions(pkgs[dir])
		for _, f := range pkgs[dir].files {
			imports := importNames(f)
			for _, decl := range f.Decls {
				ast.Inspect(decl, func(n ast.Node) bool {
					switch v := n.(type) {
					case *ast.CompositeLit:
						if isAuthOptions(v.Type, imports) {
							out.literals = append(out.literals, v)
							out.locals = append(out.locals, readable(declDefinitions(decl), globals))
						}
					case *ast.AssignStmt:
						out.assigned = out.assigned || assignsRoles(v)
					}
					return true
				})
			}
		}
	}
	return out
}

// assignsRoles: the statement assigns to a field Roles.
func assignsRoles(s *ast.AssignStmt) bool {
	for _, lhs := range s.Lhs {
		if sel, ok := lhs.(*ast.SelectorExpr); ok && sel.Sel.Name == "Roles" {
			return true
		}
	}
	return false
}

// rolesOfOptions is the role set of one auth.Options literal.
func rolesOfOptions(lit *ast.CompositeLit, locals map[string]ast.Expr) *projectRoles {
	for _, elt := range lit.Elts {
		kv, ok := elt.(*ast.KeyValueExpr)
		if !ok {
			continue
		}
		if key, ok := kv.Key.(*ast.Ident); !ok || key.Name != "Roles" {
			continue
		}
		roles, read := rolesOf(kv.Value, locals, nil, 0)
		if read && len(roles) == 0 { // no roles (nil or empty) is the predefined set, as in auth.Options.RoleSet
			roles = tokencheck.AllRoles
		}
		return &projectRoles{roles: roles, read: read}
	}
	return &projectRoles{roles: tokencheck.AllRoles, read: true}
}

// isAuthOptions: the type is Options of the module's auth part (auth.Options with its import name).
func isAuthOptions(t ast.Expr, imports map[string]string) bool {
	sel, ok := t.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "Options" {
		return false
	}
	pkg, ok := sel.X.(*ast.Ident)
	return ok && imports[pkg.Name] == moduleAuth
}
