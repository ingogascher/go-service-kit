package main

import (
	"cmp"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"path"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/tools/go/packages"
)

const (
	ormPath    = "gorm.io/gorm"
	clausePath = ormPath + "/clause"
)

// databaseImports are the packages that bind code to one database or go around the ORM, with everything below them.
var databaseImports = []string{
	"database/sql", "github.com/jackc/pgx", "github.com/lib/pq", "github.com/glebarez", "github.com/mattn/go-sqlite3", "modernc.org/sqlite",
	"gorm.io/driver", "gorm.io/datatypes", "gorm.io/hints",
}

// conditionAt is the first argument of a method of the ORM that is a condition.
var conditionAt = map[string]int{
	"Where": 0, "Not": 0, "Or": 0, "Having": 0, "First": 1, "Last": 1, "Take": 1, "Find": 1, "FirstOrInit": 1, "FirstOrCreate": 1, "Delete": 1,
}

// takesNames are the methods of the ORM whose text is the name of a column or an association, written out in the code.
var takesNames = []string{"Order", "Group", "Select", "Distinct", "Pluck", "Joins", "InnerJoins", "Preload"}

// outsideRepository are the methods of the ORM every code may call: they carry the context and hold a transaction.
var outsideRepository = []string{"WithContext", "Transaction"}

var (
	allowed     = regexp.MustCompile(`// policy: allow — \S`)
	nameOnly    = regexp.MustCompile(`^[A-Za-z_][\w.]*( (?i:asc|desc))?$`)
	databaseTag = regexp.MustCompile(`(?i)(^|;)\s*(type|check|where|expression|default:[^;]*\()`)
)

// violation is a place that breaks a rule.
type violation struct {
	file    string
	line    int
	problem string
}

func (v violation) compare(o violation) int {
	return cmp.Or(cmp.Compare(v.file, o.file), cmp.Compare(v.line, o.line), cmp.Compare(v.problem, o.problem))
}

// checker checks one file.
type checker struct {
	pkg     *packages.Package
	name    string
	queries bool // the file may build queries and know table classes: repository, migration or test
	allowed map[int]bool
	found   []violation
}

// checkFile are the violations in the file with the name relative to the module.
func checkFile(pkg *packages.Package, file *ast.File, name string) []violation {
	c := &checker{pkg: pkg, name: name, queries: mayQuery(name), allowed: map[int]bool{}}
	for _, group := range file.Comments {
		for _, comment := range group.List {
			if allowed.MatchString(comment.Text) {
				c.allowed[pkg.Fset.Position(comment.Pos()).Line] = true
			}
		}
	}
	ast.Inspect(file, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.ImportSpec:
			c.checkImport(n)
		case *ast.CallExpr:
			c.checkCall(n)
		case *ast.Field:
			c.checkTag(n)
		case *ast.Ident:
			c.checkName(n)
		}
		return true
	})
	return c.found
}

// mayQuery: the file is a repository, a migration or a test.
func mayQuery(name string) bool {
	dirs := strings.Split(path.Dir(name), "/")
	base := path.Base(name)
	return base == "repository.go" || strings.HasSuffix(base, "_repository.go") ||
		base == "migrations.go" || slices.Contains(dirs, "migrations") ||
		strings.HasSuffix(base, "_test.go") || slices.Contains(dirs, "tests")
}

func (c *checker) report(at token.Pos, problem string) {
	line := c.pkg.Fset.Position(at).Line
	if !c.allowed[line] {
		c.found = append(c.found, violation{file: c.name, line: line, problem: problem})
	}
}

func (c *checker) checkImport(spec *ast.ImportSpec) {
	imported, _ := strconv.Unquote(spec.Path.Value)
	for _, p := range databaseImports {
		if imported == p || strings.HasPrefix(imported, p+"/") {
			c.report(spec.Pos(), "Import von "+imported+": die Bindung an eine Datenbank gehört nicht in den Code")
		}
	}
}

// checkCall refuses SQL as text in a call of the ORM.
func (c *checker) checkCall(call *ast.CallExpr) {
	selector, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if !ok {
		return
	}
	method, ok := c.pkg.TypesInfo.Uses[selector.Sel].(*types.Func)
	if !ok || !isMethod(method) || method.Pkg() == nil || method.Pkg().Path() != ormPath {
		return
	}
	if first, ok := conditionAt[method.Name()]; ok && len(call.Args) > first && c.isText(call.Args[first]) {
		c.report(selector.Sel.Pos(), "Bedingung als Text in "+method.Name()+": mit map[string]any oder clause.Eq bauen")
	}
	if composed := method.Name() == "Table"; composed || slices.Contains(takesNames, method.Name()) {
		c.checkNames(call, selector.Sel, composed)
	}
}

// checkNames refuses text that is not a name in a call that takes names; only the name of a table may be composed.
func (c *checker) checkNames(call *ast.CallExpr, method *ast.Ident, composed bool) {
	for _, arg := range call.Args {
		value := c.pkg.TypesInfo.Types[arg].Value
		switch {
		case value == nil && !composed && c.isText(arg):
			c.report(method.Pos(), "zusammengesetzter Text in "+method.Name+": dort steht nur ein Name, ausgeschrieben")
		case value != nil && value.Kind() == constant.String && !nameOnly.MatchString(constant.StringVal(value)):
			c.report(method.Pos(), "SQL als Text in "+method.Name+": dort steht nur ein Name")
		}
	}
}

func (c *checker) isText(e ast.Expr) bool {
	t := c.pkg.TypesInfo.TypeOf(e)
	if t == nil {
		return false
	}
	basic, ok := t.Underlying().(*types.Basic)
	return ok && basic.Info()&types.IsString != 0
}

// checkTag refuses what only one database knows in the tag of a table class.
func (c *checker) checkTag(field *ast.Field) {
	if tag := ormTag(field.Tag); databaseTag.MatchString(tag) {
		c.report(field.Tag.Pos(), "Typ oder SQL im Tag gorm: den Typ der Spalte wählt das ORM")
	}
}

func ormTag(literal *ast.BasicLit) string {
	if literal == nil {
		return ""
	}
	tag, _ := strconv.Unquote(literal.Value)
	return reflect.StructTag(tag).Get("gorm")
}

// checkName checks what a name in the code stands for.
func (c *checker) checkName(ident *ast.Ident) {
	switch object := c.pkg.TypesInfo.ObjectOf(ident).(type) {
	case *types.Func:
		c.checkFunction(ident, object)
	case *types.Var:
		if object.IsField() {
			c.checkField(ident, object)
		}
	case *types.TypeName:
		if isOf(object, clausePath, "Expr", "NamedExpr") {
			c.report(ident.Pos(), "SQL als Text ("+object.Name()+")")
		}
		if !c.queries && isTableClass(object) {
			c.report(ident.Pos(), "Tabellenklasse "+object.Name()+" außerhalb eines Repositorys")
		}
	}
}

// checkField refuses fields of the ORM that carry SQL as text or something only one database knows.
func (c *checker) checkField(ident *ast.Ident, field *types.Var) {
	switch {
	case isOf(field, ormPath, "Dialector"):
		c.report(ident.Pos(), "Frage nach der Datenbank: welche läuft, sagt nur DATABASE_URL")
	case isOf(field, clausePath, "Raw"): // of a column or a table
		c.report(ident.Pos(), "Name als roher Text (Raw)")
	case isOf(field, clausePath, "Options"): // of a row lock, such as SKIP LOCKED
		c.report(ident.Pos(), "Option der Zeilensperre: nicht jede Datenbank kennt sie")
	}
}

func (c *checker) checkFunction(ident *ast.Ident, function *types.Func) {
	if !isOf(function, ormPath, function.Name()) {
		return
	}
	switch name := function.Name(); {
	case isMethod(function) && (name == "Raw" || name == "Exec"), !isMethod(function) && name == "Expr":
		c.report(ident.Pos(), "SQL als Text ("+name+")")
	case isMethod(function) && name == "DB":
		c.report(ident.Pos(), "Zugriff am ORM vorbei (DB)")
	case !c.queries && (buildsQueries(function) && !slices.Contains(outsideRepository, name) || name == "G"):
		c.report(ident.Pos(), "Abfrage ("+name+") außerhalb eines Repositorys")
	}
}

func isMethod(f *types.Func) bool { return f.Signature().Recv() != nil }

// buildsQueries: a method of the ORM's database, not of what a query answers, such as the type of a column.
func buildsQueries(f *types.Func) bool {
	receiver := f.Signature().Recv()
	if receiver == nil {
		return false
	}
	pointer, ok := receiver.Type().(*types.Pointer)
	if !ok {
		return false
	}
	named, ok := pointer.Elem().(*types.Named)
	return ok && isOf(named.Obj(), ormPath, "DB")
}

// isOf: the object is one of the names in the package.
func isOf(object types.Object, pkg string, names ...string) bool {
	return object.Pkg() != nil && object.Pkg().Path() == pkg && slices.Contains(names, object.Name())
}

// isTableClass: a struct with a tag of the ORM or a method TableName.
func isTableClass(object *types.TypeName) bool {
	named, ok := types.Unalias(object.Type()).(*types.Named)
	if !ok {
		return false
	}
	fields, ok := named.Underlying().(*types.Struct)
	if !ok {
		return false
	}
	for i := range fields.NumFields() {
		if _, ok := reflect.StructTag(fields.Tag(i)).Lookup("gorm"); ok {
			return true
		}
	}
	for method := range named.Methods() {
		if method.Name() == "TableName" {
			return true
		}
	}
	return false
}
