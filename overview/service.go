package overview

import (
	"go/ast"
	"go/types"
	"io/fs"
	"path"
	"regexp"
	"strings"
)

// The targets of a slice besides the Go building blocks.
const (
	targetDatabase = "Datenbank"
	targetBroker   = "Broker"
)

// dataMarker marks a struct as a data object: a line of its doc comment.
const dataMarker = "overview:data"

// serviceModel is what the overview of a Go service shows.
type serviceModel struct {
	name, purpose string
	slices        []sliceModel
	routes        []route
	events        []eventUse
	migrations    migrations
	tables        []string
	tests         []testRef
	source        fs.FS // where the service was read: the repository, or the view of an auth service from the module
}

// sliceModel is a slice under internal/features/.
type sliceModel struct {
	name, sentence string
	targets        []string // database, broker and Go building blocks it depends on, directly or through shared code
	routes         []route
	events         []eventUse // events whose name a string of its code (or of a shared function it calls) is
	tables         []string   // tables whose name a string of its code (or of shared code it uses) contains
	data           []dataObject
}

// dataObject is a struct marked with overview:data.
type dataObject struct {
	name   string
	fields [][2]string // name, type
}

// readService reads the model of the Go service at the root.
// An auth service from the module (its command imports the auth part) is read from the module version it builds with.
func readService(fsys fs.FS, root string) (serviceModel, error) {
	name := commandName(fsys)
	s := serviceModel{name: name, purpose: sentence(packageComment(fsys, "cmd/"+name))}
	module := modulePath(fsys)
	fromModule := usesModuleAuth(fsys, name)
	var project *projectRoles
	if fromModule {
		project = projectRoleSet(fsys, name)
		view, err := moduleAuthView(fsys, root, name)
		if err != nil {
			return s, err
		}
		fsys, module = view, moduleAuth
	}
	s.source = fsys
	internal, err := readPackages(fsys, "internal")
	if err != nil {
		return s, err
	}
	s.migrations = findMigrations(fsys)
	s.tables = s.migrations.tables(fsys)
	registry, err := readRegistry(fsys, path.Join(contractDir, registryFile))
	if err != nil {
		return s, err
	}
	if fromModule {
		registry = withModuleEvents(registry, name)
	}
	for _, e := range eventsOf(registry, name) {
		e.fields, e.schema = eventFields(fsys, e.name)
		if !e.schema && fromModule {
			e.fields, e.schema = eventFields(moduleEventSchemas(), e.name)
		}
		s.events = append(s.events, e)
	}
	described := descriptions(fsys, name)
	for _, r := range serviceRoutes(fsys, module, project) {
		r.description, r.inContract = described[r.method+" "+r.path]
		s.routes = append(s.routes, r)
	}
	for _, slice := range subdirs(fsys, "internal/features") {
		s.slices = append(s.slices, s.readSlice(internal, module, slice))
	}
	s.tests = findTests(fsys, "schemas")
	return s, nil
}

func (s serviceModel) readSlice(internal map[string]*goPackage, module, name string) sliceModel {
	dir := "internal/features/" + name
	m := sliceModel{name: name, sentence: gapNoComment}
	var own []*goPackage
	for _, d := range sortedKeys(internal) {
		if d == dir || strings.HasPrefix(d, dir+"/") {
			own = append(own, internal[d])
		}
	}
	if pkg := internal[dir]; pkg != nil {
		m.sentence = sentence(pkg.comment)
	}
	reached := reach(own, internal, module)
	m.targets = targetsOf(reached)
	m.tables = tablesUsed(reached, s.tables)
	m.events = sliceEvents(own, internal, module, s.events)
	m.data = dataObjects(own)
	for _, r := range s.routes {
		if r.slice == name {
			m.routes = append(m.routes, r)
		}
	}
	return m
}

// reach are the packages of the slice and the shared packages of the service they use, directly or in turn.
func reach(own []*goPackage, internal map[string]*goPackage, module string) []*goPackage {
	seen := map[string]bool{}
	var out []*goPackage
	queue := append([]*goPackage{}, own...)
	for len(queue) > 0 {
		pkg := queue[0]
		queue = queue[1:]
		if seen[pkg.dir] {
			continue
		}
		seen[pkg.dir] = true
		out = append(out, pkg)
		for _, imp := range pkg.imports {
			dir, ok := strings.CutPrefix(imp, module+"/")
			if ok && isShared(dir) && internal[dir] != nil {
				queue = append(queue, internal[dir])
			}
		}
	}
	return out
}

// isShared: code under internal/ that is neither a slice nor the wiring in internal/app.
func isShared(dir string) bool {
	return strings.HasPrefix(dir, "internal/") && !strings.HasPrefix(dir, "internal/features/") &&
		dir != "internal/app" && !strings.HasPrefix(dir, "internal/app/")
}

// targetsOf are the database, the broker and the Go building blocks the packages import, in this order.
func targetsOf(pkgs []*goPackage) []string {
	var db, broker bool
	blocks := map[string]bool{}
	for _, pkg := range pkgs {
		for _, imp := range pkg.imports {
			switch {
			case strings.HasPrefix(imp, "github.com/jackc/pgx"), strings.HasPrefix(imp, "gorm.io/"), imp == "database/sql",
				buildingBlock(imp) == "database":
				db = true
			case buildingBlock(imp) == "messaging" && strings.HasPrefix(imp, "bausteine/"):
				broker = true // projects before the module: the copy of messaging stands for the broker
			case buildingBlock(imp) != "":
				broker = broker || buildingBlock(imp) == "messaging"
				blocks[buildingBlock(imp)] = true
			}
		}
	}
	var out []string
	if db {
		out = append(out, targetDatabase)
	}
	if broker {
		out = append(out, targetBroker)
	}
	return append(out, sortedKeys(blocks)...)
}

// tablesUsed are the tables whose name stands as a word in a string of the packages: an approximation.
func tablesUsed(pkgs []*goPackage, tables []string) []string {
	var out []string
	for _, t := range tables {
		word := regexp.MustCompile(`\b` + regexp.QuoteMeta(t) + `\b`)
	search:
		for _, pkg := range pkgs {
			for _, s := range pkg.strings {
				if word.MatchString(s) {
					out = append(out, t)
					break search
				}
			}
		}
	}
	return out
}

// dataObjects are the structs of the packages whose doc comment has the line overview:data, in source order.
func dataObjects(pkgs []*goPackage) []dataObject {
	var out []dataObject
	for _, pkg := range pkgs {
		for _, f := range pkg.files {
			for _, decl := range f.Decls {
				out = append(out, markedStructs(decl)...)
			}
		}
	}
	return out
}

func markedStructs(decl ast.Decl) []dataObject {
	gen, ok := decl.(*ast.GenDecl)
	if !ok {
		return nil
	}
	var out []dataObject
	for _, spec := range gen.Specs {
		ts, ok := spec.(*ast.TypeSpec)
		if !ok {
			continue
		}
		st, ok := ts.Type.(*ast.StructType)
		doc := ts.Doc
		if doc == nil && len(gen.Specs) == 1 {
			doc = gen.Doc
		}
		if ok && marked(doc) {
			out = append(out, dataObject{name: ts.Name.Name, fields: structFields(st)})
		}
	}
	return out
}

func marked(doc *ast.CommentGroup) bool {
	if doc == nil {
		return false
	}
	for _, c := range doc.List {
		if strings.TrimSpace(strings.TrimPrefix(c.Text, "//")) == dataMarker {
			return true
		}
	}
	return false
}

func structFields(st *ast.StructType) [][2]string {
	var out [][2]string
	for _, f := range st.Fields.List {
		typ := types.ExprString(f.Type)
		if len(f.Names) == 0 {
			out = append(out, [2]string{typ, typ})
		}
		for _, n := range f.Names {
			out = append(out, [2]string{n.Name, typ})
		}
	}
	return out
}
