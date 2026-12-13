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
	pkgs, _ := readPackages(fsys, "cmd/"+command)
	var literals []*ast.CompositeLit
	var locals []map[string]ast.Expr
	assigned := false
	for _, dir := range sortedKeys(pkgs) {
		globals := packageDefinitions(pkgs[dir])
		for _, f := range pkgs[dir].files {
			imports := importNames(f)
			for _, decl := range f.Decls {
				ast.Inspect(decl, func(n ast.Node) bool {
					switch v := n.(type) {
					case *ast.CompositeLit:
						if isAuthOptions(v.Type, imports) {
							literals = append(literals, v)
							locals = append(locals, readable(declDefinitions(decl), globals))
						}
					case *ast.AssignStmt:
						for _, lhs := range v.Lhs {
							if sel, ok := lhs.(*ast.SelectorExpr); ok && sel.Sel.Name == "Roles" {
								assigned = true
							}
						}
					}
					return true
				})
			}
		}
	}
	if len(literals) != 1 || assigned {
		return &projectRoles{}
	}
	for _, elt := range literals[0].Elts {
		kv, ok := elt.(*ast.KeyValueExpr)
		if !ok {
			continue
		}
		if key, ok := kv.Key.(*ast.Ident); !ok || key.Name != "Roles" {
			continue
		}
		roles, read := rolesOf(kv.Value, locals[0], nil, 0)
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
