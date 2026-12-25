package overview

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"io/fs"
	"maps"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/ingogascher/go-service-kit/gateway"
	"github.com/ingogascher/go-service-kit/tokencheck"
)

// route is an HTTP route a service registers.
type route struct {
	method, path string
	roles        []tokencheck.Role // nil: reachable without sign-in
	rolesUnread  bool              // the roles are set, but the overview cannot read them
	slice        string            // empty: the handler belongs to no slice
	description  string            // from the contract (summary, else description)
	inContract   bool              // the contract describes the route (its text may be empty)
}

// roleSets are the role lists of the route table by the name of their tokencheck identifier.
var roleSets = map[string][]tokencheck.Role{
	"AllRoles":  tokencheck.AllRoles,
	"RoleAdmin": {tokencheck.RoleAdmin},
	"RoleUser":  {tokencheck.RoleUser},
	"RoleGuest": {tokencheck.RoleGuest},
}

// rolesText is how the overview names the roles of a route.
func rolesText(r route) string {
	if r.rolesUnread {
		return "Lücke: Rollen nicht lesbar"
	}
	if r.roles == nil {
		return "öffentlich"
	}
	names := make([]string, len(r.roles))
	for i, role := range r.roles {
		names[i] = string(role)
	}
	return strings.Join(names, ", ")
}

// serviceRoutes are the entries of the route tables ([]tokencheck.Route) in internal/app and in the commands (cmd/),
// in their order. project is the role set an auth service of the module gets from its project (RoleSet() in the table);
// nil for any other service.
func serviceRoutes(fsys fs.FS, module string, project *projectRoles) []route {
	pkgs, _ := readPackages(fsys, "internal/app")
	cmds, _ := readPackages(fsys, "cmd")
	maps.Copy(pkgs, cmds)
	var out []route
	for _, dir := range sortedKeys(pkgs) {
		globals := packageDefinitions(pkgs[dir])
		for _, f := range pkgs[dir].files {
			out = append(out, routesOfFile(f, module, globals, project)...)
		}
	}
	return out
}

func routesOfFile(f *ast.File, module string, globals definitions, project *projectRoles) []route {
	imports := importNames(f)
	var out []route
	for _, decl := range f.Decls {
		locals := declDefinitions(decl)
		names := names{values: maps.Clone(globals.values), roles: readable(locals, globals), project: project}
		maps.Copy(names.values, locals.values)
		ast.Inspect(decl, func(n ast.Node) bool {
			lit, ok := n.(*ast.CompositeLit)
			if !ok || !isRouteList(lit, imports) {
				return true
			}
			for _, elt := range lit.Elts {
				if entry, ok := elt.(*ast.CompositeLit); ok {
					if r, ok := routeOf(entry, imports, names, module); ok {
						out = append(out, r)
					}
				}
			}
			return false
		})
	}
	return out
}

// isRouteList: the literal is a []tokencheck.Route.
func isRouteList(lit *ast.CompositeLit, imports map[string]string) bool {
	arr, ok := lit.Type.(*ast.ArrayType)
	if !ok {
		return false
	}
	sel, ok := arr.Elt.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "Route" {
		return false
	}
	x, ok := sel.X.(*ast.Ident)
	return ok && isTokencheck(imports[x.Name])
}

// definitions are the variables defined in a part of the code: how often each name is defined (declared, assigned,
// a parameter or a range variable) and its last value.
type definitions struct {
	count  map[string]int
	values map[string]ast.Expr
}

func newDefinitions() definitions {
	return definitions{count: map[string]int{}, values: map[string]ast.Expr{}}
}

func (d definitions) add(name string, value ast.Expr) {
	d.count[name]++
	if value != nil {
		d.values[name] = value
	}
}

func (d definitions) addFields(fields *ast.FieldList) {
	if fields == nil {
		return
	}
	for _, field := range fields.List {
		for _, id := range field.Names {
			d.add(id.Name, nil)
		}
	}
}

// names are what an entry of a route table can refer to: values for the handler (the last value wins), roles only
// for names defined exactly once (readable).
type names struct {
	values  map[string]ast.Expr
	roles   map[string]ast.Expr
	project *projectRoles
}

// readable are the names whose value is certain without scopes: defined exactly once, in the declaration or else in
// the package. Any other name is not read, so the overview never names roles a route might not have.
func readable(local, global definitions) map[string]ast.Expr {
	out := map[string]ast.Expr{}
	for name, value := range local.values {
		if local.count[name] == 1 && global.count[name] == 0 {
			out[name] = value
		}
	}
	for name, value := range global.values {
		if global.count[name] == 1 && local.count[name] == 0 {
			out[name] = value
		}
	}
	return out
}

// packageDefinitions are the package-level variables of a package (only the top level of each declaration).
func packageDefinitions(pkg *goPackage) definitions {
	d := newDefinitions()
	for _, f := range pkg.files {
		for _, decl := range f.Decls {
			gen, ok := decl.(*ast.GenDecl)
			if !ok {
				continue
			}
			for _, spec := range gen.Specs {
				if vs, ok := spec.(*ast.ValueSpec); ok {
					addValueSpec(d, vs)
				}
			}
		}
	}
	return d
}

// declDefinitions are the variables a declaration defines anywhere inside, in every scope: x := …, x = …, var x,
// parameters, results and receivers of functions and function literals, range variables.
func declDefinitions(decl ast.Decl) definitions {
	d := newDefinitions()
	if fn, ok := decl.(*ast.FuncDecl); ok {
		d.addFields(fn.Recv)
	}
	ast.Inspect(decl, func(n ast.Node) bool {
		switch s := n.(type) {
		case *ast.AssignStmt:
			for i, lhs := range s.Lhs {
				if id, ok := lhs.(*ast.Ident); ok && id.Name != "_" {
					var value ast.Expr
					if len(s.Lhs) == len(s.Rhs) {
						value = s.Rhs[i]
					}
					d.add(id.Name, value)
				}
			}
		case *ast.ValueSpec:
			addValueSpec(d, s)
		case *ast.FuncType:
			d.addFields(s.Params)
			d.addFields(s.Results)
		case *ast.RangeStmt:
			for _, e := range []ast.Expr{s.Key, s.Value} {
				if id, ok := e.(*ast.Ident); ok {
					d.add(id.Name, nil)
				}
			}
		}
		return true
	})
	return d
}

func addValueSpec(d definitions, vs *ast.ValueSpec) {
	for i, id := range vs.Names {
		var value ast.Expr
		if i < len(vs.Values) {
			value = vs.Values[i]
		}
		d.add(id.Name, value)
	}
}

func routeOf(entry *ast.CompositeLit, imports map[string]string, refs names, module string) (route, bool) {
	var r route
	for _, elt := range entry.Elts {
		kv, ok := elt.(*ast.KeyValueExpr)
		if !ok {
			continue
		}
		key, _ := kv.Key.(*ast.Ident)
		if key == nil {
			continue
		}
		switch key.Name {
		case "Pattern":
			r.method, r.path = splitPattern(stringValue(kv.Value))
		case "Roles":
			var read bool
			r.roles, read = rolesOf(kv.Value, refs.roles, refs.project, 0)
			r.rolesUnread = !read
		case "Handler":
			r.slice = sliceOf(kv.Value, imports, refs.values, module, 0)
		}
	}
	return r, r.path != ""
}

func stringValue(e ast.Expr) string {
	if lit, ok := e.(*ast.BasicLit); ok && lit.Kind == token.STRING {
		return unquote(lit.Value)
	}
	return ""
}

// splitPattern splits a ServeMux pattern "GET /path" into method and path.
func splitPattern(pattern string) (string, string) {
	method, p, found := strings.Cut(pattern, " ")
	if !found {
		return "ANY", pattern
	}
	return method, strings.TrimSpace(p)
}

// rolesOf evaluates the Roles of an entry: a tokencheck role list, a literal of roles or a variable or constant (local
// or of the package) holding one or a role name; nil is a route without sign-in. A call RoleSet() in the auth service of
// the module is the role set of its project (projectRoleSet). Anything else — another call, an unknown identifier — is
// not read (false), so the overview never calls such a route public.
func rolesOf(e ast.Expr, locals map[string]ast.Expr, project *projectRoles, depth int) ([]tokencheck.Role, bool) {
	if depth > 3 {
		return nil, false
	}
	switch v := e.(type) {
	case *ast.BasicLit:
		if s := stringValue(v); s != "" {
			return []tokencheck.Role{tokencheck.Role(s)}, true
		}
	case *ast.SelectorExpr:
		roles, ok := roleSets[v.Sel.Name]
		return roles, ok
	case *ast.CallExpr:
		if sel, ok := v.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "RoleSet" && len(v.Args) == 0 && project != nil {
			return project.roles, project.read
		}
	case *ast.Ident:
		if v.Name == "nil" {
			return nil, true
		}
		if value, ok := locals[v.Name]; ok {
			return rolesOf(value, locals, project, depth+1)
		}
	case *ast.CompositeLit:
		return rolesOfList(v, locals, project, depth)
	}
	return nil, false
}

// rolesOfList evaluates a literal of roles: every element must be readable.
func rolesOfList(lit *ast.CompositeLit, locals map[string]ast.Expr, project *projectRoles, depth int) ([]tokencheck.Role, bool) {
	roles := []tokencheck.Role{}
	for _, elt := range lit.Elts {
		r, ok := rolesOf(elt, locals, project, depth+1)
		if !ok {
			return nil, false
		}
		roles = append(roles, r...)
	}
	return roles, true
}

// sliceOf is the slice whose package the handler expression uses first, following local variables.
func sliceOf(e ast.Expr, imports map[string]string, locals map[string]ast.Expr, module string, depth int) string {
	prefix := module + "/internal/features/"
	found := ""
	ast.Inspect(e, func(n ast.Node) bool {
		id, ok := n.(*ast.Ident)
		if found != "" || !ok {
			return found == ""
		}
		if p, ok := imports[id.Name]; ok && strings.HasPrefix(p, prefix) {
			found, _, _ = strings.Cut(strings.TrimPrefix(p, prefix), "/")
		} else if value, ok := locals[id.Name]; ok && depth < 3 {
			found = sliceOf(value, imports, locals, module, depth+1)
		}
		return found == ""
	})
	return found
}

// gatewayRoute is an entry of the route list of the gateway.
type gatewayRoute struct {
	method, path, upstream string
	public                 bool
	roles                  []tokencheck.Role // nil: every role of the role set
	rolesUnread            bool              // the roles are set, but the overview cannot read them
	exceptions             []string          // own settings of the route: prefix, limit, read timeout, Authorization, token
}

// gatewayRoutes are the entries of the route list ([]Route{…} of a struct with Method, Path, Upstream, Public, or
// []gateway.Route{…} of the module) under internal/ and cmd/, in their order.
func gatewayRoutes(fsys fs.FS) []gatewayRoute {
	pkgs, _ := readPackages(fsys, "internal")
	cmds, _ := readPackages(fsys, "cmd")
	maps.Copy(pkgs, cmds)
	var out []gatewayRoute
	for _, dir := range sortedKeys(pkgs) {
		consts := stringConstants(pkgs[dir])
		fields := routeFields(pkgs[dir])
		globals := packageDefinitions(pkgs[dir])
		for _, f := range pkgs[dir].files {
			for _, decl := range f.Decls {
				roles := readable(declDefinitions(decl), globals)
				ast.Inspect(decl, func(n ast.Node) bool {
					lit, ok := n.(*ast.CompositeLit)
					if !ok || !isLocalRouteList(lit) {
						return true
					}
					for _, elt := range lit.Elts {
						if entry, ok := elt.(*ast.CompositeLit); ok {
							out = append(out, gatewayRouteOf(entry, fields, consts, roles))
						}
					}
					return false
				})
			}
		}
	}
	return out
}

func isLocalRouteList(lit *ast.CompositeLit) bool {
	arr, ok := lit.Type.(*ast.ArrayType)
	if !ok {
		return false
	}
	switch elt := arr.Elt.(type) {
	case *ast.Ident:
		return elt.Name == "Route"
	case *ast.SelectorExpr:
		pkg, _ := elt.X.(*ast.Ident)
		return elt.Sel.Name == "Route" && (pkg == nil || pkg.Name != "tokencheck")
	}
	return false
}

// routeFields are the field names of the struct Route in their order.
func routeFields(pkg *goPackage) []string {
	var fields []string
	for _, f := range pkg.files {
		ast.Inspect(f, func(n ast.Node) bool {
			spec, ok := n.(*ast.TypeSpec)
			if !ok || spec.Name.Name != "Route" {
				return true
			}
			if st, ok := spec.Type.(*ast.StructType); ok {
				for _, field := range st.Fields.List {
					for _, name := range field.Names {
						fields = append(fields, name.Name)
					}
				}
			}
			return false
		})
	}
	return fields
}

// stringConstants are the string constants of a package by name.
func stringConstants(pkg *goPackage) map[string]string {
	consts := map[string]string{}
	for _, f := range pkg.files {
		ast.Inspect(f, func(n ast.Node) bool {
			if spec, ok := n.(*ast.ValueSpec); ok {
				for i, name := range spec.Names {
					if i < len(spec.Values) {
						if s := moduleString(spec.Values[i]); s != "" {
							consts[name.Name] = s
						} else if s := stringValue(spec.Values[i]); s != "" {
							consts[name.Name] = s
						}
					}
				}
			}
			return true
		})
	}
	return consts
}

// gatewayRouteOf reads an entry of the route list; roles are the names whose value is certain (readable).
func gatewayRouteOf(entry *ast.CompositeLit, fields []string, consts map[string]string, roles map[string]ast.Expr) gatewayRoute {
	values := map[string]ast.Expr{}
	for i, elt := range entry.Elts {
		if kv, ok := elt.(*ast.KeyValueExpr); ok {
			if key, ok := kv.Key.(*ast.Ident); ok {
				values[key.Name] = kv.Value
			}
		} else if i < len(fields) {
			values[fields[i]] = elt
		}
	}
	r := gatewayRoute{
		method:   methodOf(values["Method"]),
		path:     resolveString(values["Path"], consts),
		upstream: resolveString(values["Upstream"], consts),
		public:   isTrue(values["Public"]),
	}
	if e, ok := values["Roles"]; ok {
		var read bool
		r.roles, read = rolesOf(e, roles, nil, 0)
		r.rolesUnread = !read
	}
	if isTrue(values["StripPrefix"]) {
		r.exceptions = append(r.exceptions, "Präfix abgeschnitten (X-Forwarded-Prefix)")
	}
	if e, ok := values["MaxBodyBytes"]; ok && !isNil(e) {
		r.exceptions = append(r.exceptions, "Grenze "+bytesText(pointee(e)))
	}
	if e, ok := values["ReadTimeout"]; ok && !isNil(e) {
		r.exceptions = append(r.exceptions, "Lesezeit "+durationText(pointee(e)))
	}
	if isTrue(values["PassAuthorization"]) {
		r.exceptions = append(r.exceptions, "Authorization durchgereicht")
	}
	if isTrue(values["WithoutToken"]) {
		r.exceptions = append(r.exceptions, "kein Token für das Ziel")
	}
	return r
}

// accessText is how the overview names the access of a gateway route: public, any valid token, its roles or a gap.
func (r gatewayRoute) accessText() string {
	switch {
	case r.public:
		return accessPublic
	case r.rolesUnread:
		return "Lücke: Rollen nicht lesbar"
	case len(r.roles) == 0:
		return accessToken
	}
	names := make([]string, len(r.roles))
	for i, role := range r.roles {
		names[i] = string(role)
	}
	return strings.Join(names, ", ")
}

func isNil(e ast.Expr) bool {
	id, ok := e.(*ast.Ident)
	return ok && id.Name == "nil"
}

// pointee is x of new(x); any other expression stays.
func pointee(e ast.Expr) ast.Expr {
	if call, ok := e.(*ast.CallExpr); ok && len(call.Args) == 1 {
		if fn, ok := call.Fun.(*ast.Ident); ok && fn.Name == "new" {
			return call.Args[0]
		}
	}
	return e
}

// bytesText is a constant number of bytes in MiB or KiB where it divides evenly; otherwise the expression as written.
func bytesText(e ast.Expr) string {
	n, ok := constantInt(e)
	switch {
	case !ok:
		return types.ExprString(e)
	case n > 0 && n%(1<<20) == 0:
		return fmt.Sprintf("%d MiB", n>>20)
	case n > 0 && n%(1<<10) == 0:
		return fmt.Sprintf("%d KiB", n>>10)
	}
	return fmt.Sprintf("%d Bytes", n)
}

// durationText is a constant duration as Go writes it (5m0s); otherwise the expression as written.
func durationText(e ast.Expr) string {
	if n, ok := constantInt(e); ok {
		return time.Duration(n).String()
	}
	return types.ExprString(e)
}

// durationUnits are the units of the package time a constant duration names.
var durationUnits = map[string]int64{
	"Nanosecond": int64(time.Nanosecond), "Microsecond": int64(time.Microsecond), "Millisecond": int64(time.Millisecond),
	"Second": int64(time.Second), "Minute": int64(time.Minute), "Hour": int64(time.Hour),
}

// constantInt evaluates a constant integer expression of literals, the units of time, conversions (int64(x),
// time.Duration(x)) and the operators + - * / << >>.
func constantInt(e ast.Expr) (int64, bool) {
	switch v := e.(type) {
	case *ast.BasicLit:
		n, err := strconv.ParseInt(strings.ReplaceAll(v.Value, "_", ""), 0, 64)
		return n, v.Kind == token.INT && err == nil
	case *ast.ParenExpr:
		return constantInt(v.X)
	case *ast.SelectorExpr:
		if pkg, ok := v.X.(*ast.Ident); ok && pkg.Name == "time" {
			n, ok := durationUnits[v.Sel.Name]
			return n, ok
		}
	case *ast.CallExpr:
		if len(v.Args) == 1 {
			return constantInt(v.Args[0])
		}
	case *ast.UnaryExpr:
		if n, ok := constantInt(v.X); ok && v.Op == token.SUB {
			return -n, true
		}
	case *ast.BinaryExpr:
		return binaryInt(v)
	}
	return 0, false
}

func binaryInt(v *ast.BinaryExpr) (int64, bool) {
	x, okX := constantInt(v.X)
	y, okY := constantInt(v.Y)
	if !okX || !okY {
		return 0, false
	}
	switch v.Op {
	case token.ADD:
		return x + y, true
	case token.SUB:
		return x - y, true
	case token.MUL:
		return x * y, true
	case token.QUO:
		return x / max(y, 1), y != 0
	case token.SHL:
		return x << y, y >= 0 && y < 63
	case token.SHR:
		return x >> y, y >= 0 && y < 63
	}
	return 0, false
}

// methodOf is the method of http.MethodPost or "POST".
func methodOf(e ast.Expr) string {
	if sel, ok := e.(*ast.SelectorExpr); ok {
		return strings.ToUpper(strings.TrimPrefix(sel.Sel.Name, "Method"))
	}
	return stringValue(e)
}

// moduleString is the value of a string constant of the module the route list of a gateway names, e.g.
// gateway.UpstreamAuth.
func moduleString(e ast.Expr) string {
	if sel, ok := e.(*ast.SelectorExpr); ok && sel.Sel.Name == "UpstreamAuth" {
		return gateway.UpstreamAuth
	}
	return ""
}

func resolveString(e ast.Expr, consts map[string]string) string {
	if s := moduleString(e); s != "" {
		return s
	}
	if id, ok := e.(*ast.Ident); ok {
		return consts[id.Name]
	}
	return stringValue(e)
}

func isTrue(e ast.Expr) bool {
	id, ok := e.(*ast.Ident)
	return ok && id.Name == "true"
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
