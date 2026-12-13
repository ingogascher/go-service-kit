package overview_test

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/ingogascher/go-service-kit/overview"
)

// The fixtures under testdata/: a service with a database (shop), a service without (plain), a gateway and an
// umbrella; the schema of shop's database as tbls JSON; the resolved Compose configuration of the umbrella.
const (
	shopFixture    = "shop"
	plainFixture   = "plain"
	gatewayFixture = "gateway"
	umbrellaRoot   = "umbrella"
	shopSchema     = "testdata/shop-schema.json"
	umbrellaComp   = "testdata/umbrella-compose.json"
	overviewDir    = "docs/overview"
	coveragePage   = "docs/spec/abdeckung.md"
	readme         = "docs/overview/README.md"
	serviceMap     = "docs/overview/service-map.md"
	dataFlows      = "docs/overview/datenfluesse.md"
	dataModel      = "docs/overview/datenmodell.md"
)

// fixture copies testdata/<name> into a new directory and returns the path of the copy.
func fixture(t *testing.T, name string) string {
	t.Helper()
	dst := filepath.Join(t.TempDir(), name)
	copyTree(t, filepath.Join("testdata", name), dst)
	return dst
}

func copyTree(t *testing.T, src, dst string) {
	t.Helper()
	err := filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, path)
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o750)
		}
		raw, err := os.ReadFile(path) //nolint:gosec // G304: a file of the fixture tree
		if err != nil {
			return err
		}
		return os.WriteFile(target, raw, 0o600) //nolint:gosec // G703: inside the test's temporary tree
	})
	if err != nil {
		t.Fatalf("copy %s: %v", src, err)
	}
}

// write writes a file of the fixture at root, with its directories.
func write(t *testing.T, root, rel, content string) {
	t.Helper()
	path := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// replaceIn replaces old by new in a file of the fixture; old must be there.
func replaceIn(t *testing.T, root, rel, old, new string) {
	t.Helper()
	content := read(t, root, rel)
	if !strings.Contains(content, old) {
		t.Fatalf("%s does not contain %q", rel, old)
	}
	write(t, root, rel, strings.Replace(content, old, new, 1))
}

// read is the content of a file; a missing file fails the test.
func read(t *testing.T, root, rel string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(root, rel)) //nolint:gosec // G304: a file of the test tree
	if err != nil {
		t.Fatalf("read %s: %v", rel, err)
	}
	return string(raw)
}

// sourcesOf are the sources of a run: the schema for a service with migrations, the Compose configuration (paths
// made absolute like `docker compose config` does) for an umbrella.
func sourcesOf(t *testing.T, root string, kind overview.Kind) overview.Sources {
	t.Helper()
	switch kind {
	case overview.Umbrella:
		raw, err := os.ReadFile(umbrellaComp)
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(t.TempDir(), "compose.json")
		if err := os.WriteFile(path, []byte(strings.ReplaceAll(string(raw), "@ROOT@", root)), 0o600); err != nil { //nolint:gosec // G703: inside the test's temporary tree
			t.Fatal(err)
		}
		return overview.Sources{Compose: path}
	case overview.Service:
		if _, err := os.Stat(filepath.Join(root, "internal/shared/db/migrations")); err == nil {
			schema, _ := filepath.Abs(shopSchema)
			return overview.Sources{Schema: schema}
		}
	}
	return overview.Sources{}
}

// generate writes the overview of the repository; an error fails the test.
func generate(t *testing.T, root string, kind overview.Kind) {
	t.Helper()
	if err := overview.Generate(root, kind, sourcesOf(t, root, kind)); err != nil {
		t.Fatalf("generate %s: %v", kind, err)
	}
}

// umbrella is the fixture umbrella with its submodules: service-a (shop, with database), service-b (plain, without),
// gateway — each with its generated overview — and the contract repository.
func umbrella(t *testing.T) string {
	t.Helper()
	root := fixture(t, umbrellaRoot)
	for dir, name := range map[string]string{"service-a": shopFixture, "service-b": plainFixture, "gateway": gatewayFixture} {
		copyTree(t, filepath.Join("testdata", name), filepath.Join(root, "modules", dir))
	}
	generate(t, filepath.Join(root, "modules/service-a"), overview.Service)
	generate(t, filepath.Join(root, "modules/service-b"), overview.Service)
	generate(t, filepath.Join(root, "modules/gateway"), overview.Gateway)
	return root
}

// snapshot is every file the overview of the repository consists of (docs/overview/ and the coverage page), by path.
func snapshot(t *testing.T, root string) map[string]string {
	t.Helper()
	files := map[string]string{}
	_ = filepath.WalkDir(filepath.Join(root, overviewDir), func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			raw, _ := os.ReadFile(path) //nolint:gosec // G304: a file of the test tree
			rel, _ := filepath.Rel(root, path)
			files[rel] = string(raw)
		}
		return nil
	})
	if raw, err := os.ReadFile(filepath.Join(root, coveragePage)); err == nil { //nolint:gosec // G304: a file of the test tree
		files[coveragePage] = string(raw)
	}
	return files
}

// git runs git in dir; an error fails the test.
func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	base := []string{"-c", "user.name=Test", "-c", "user.email=test@example.invalid", "-c", "commit.gpgsign=false",
		"-c", "tag.gpgsign=false", "-c", "core.hooksPath=/dev/null"}
	cmd := exec.Command("git", append(base, args...)...) //nolint:gosec // G204: git with the test's own arguments
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

// --- Markdown ---------------------------------------------------------------------------------------------------------

var headingLine = regexp.MustCompile(`^#{1,6} `)

// section is the text below the first heading that contains title, up to the next heading of the same or a higher
// level (its subsections belong to it).
func section(page, title string) string {
	var out []string
	in, level := false, 0
	for _, line := range strings.Split(page, "\n") {
		if headingLine.MatchString(line) {
			depth := len(line) - len(strings.TrimLeft(line, "#"))
			if in && depth <= level {
				break
			}
			if !in {
				in, level = strings.Contains(line, title), depth
				continue
			}
		}
		if in {
			out = append(out, line)
		}
	}
	return strings.Join(out, "\n")
}

// details is the collapsible block (<details>) whose summary names name; empty if there is none.
func details(page, name string) string {
	for _, chunk := range strings.Split(page, "<details>")[1:] {
		end := strings.Index(chunk, "</details>")
		if end < 0 {
			continue
		}
		summary := chunk
		if i := strings.Index(chunk, "</summary>"); i >= 0 {
			summary = chunk[:i]
		}
		if containsWord(summary, name) {
			return chunk[:end]
		}
	}
	return ""
}

// containsWord: text contains name, not as part of a longer name.
func containsWord(text, name string) bool {
	return regexp.MustCompile(`(^|[^A-Za-z0-9_-])` + regexp.QuoteMeta(name) + `([^A-Za-z0-9_-]|$)`).MatchString(text)
}

// linesWith are the lines of text that contain every part.
func linesWith(text string, parts ...string) []string {
	var out []string
	for _, line := range strings.Split(text, "\n") {
		all := true
		for _, p := range parts {
			all = all && strings.Contains(line, p)
		}
		if all {
			out = append(out, line)
		}
	}
	return out
}

var linkTarget = regexp.MustCompile(`\]\(([^)\s]+)\)`)

// links are the targets of the Markdown links in text.
func links(text string) []string {
	var out []string
	for _, m := range linkTarget.FindAllStringSubmatch(text, -1) {
		out = append(out, m[1])
	}
	return out
}

// --- Mermaid ----------------------------------------------------------------------------------------------------------

// chart is a Mermaid diagram as the overview writes it: one node, edge, subgraph or style per line.
type chart struct {
	kind   string // flowchart or erDiagram
	text   string
	nodes  map[string]node
	edges  []edge
	dashed map[string]bool
}

type node struct {
	label, group string
}

type edge struct {
	from, to, label string
}

var (
	nodeLine     = regexp.MustCompile(`^\s*([A-Za-z0-9_]+)[\[\(\{]+"(.*)"[\]\)\}]+\s*$`)
	groupLine    = regexp.MustCompile(`^\s*subgraph\s+[A-Za-z0-9_]+\s*\["(.*)"\]\s*$`)
	endLine      = regexp.MustCompile(`^\s*end\s*$`)
	edgeLine     = regexp.MustCompile(`^\s*([A-Za-z0-9_]+)\s+(?:-->|---|-\.->|==>|-\.-)\s*(?:\|"(.*)"\|)?\s*([A-Za-z0-9_]+)\s*$`)
	styleLine    = regexp.MustCompile(`^\s*style\s+([A-Za-z0-9_]+)\s+(.*)$`)
	classLine    = regexp.MustCompile(`^\s*class\s+([A-Za-z0-9_,]+)\s+([A-Za-z0-9_]+)\s*;?\s*$`)
	classDefLine = regexp.MustCompile(`^\s*classDef\s+([A-Za-z0-9_]+)\s+(.*)$`)
)

// charts are the Mermaid diagrams of a page (or a part of it), in order.
func charts(text string) []chart {
	var out []chart
	parts := strings.Split(text, "```mermaid")
	for _, p := range parts[1:] {
		if end := strings.Index(p, "```"); end >= 0 {
			p = p[:end]
		}
		out = append(out, parseChart(p))
	}
	return out
}

func parseChart(text string) chart {
	c := chart{text: text, nodes: map[string]node{}, dashed: map[string]bool{}}
	var groups []string
	classes := map[string][]string{}
	dashedClass := map[string]bool{}
	for _, line := range strings.Split(text, "\n") {
		if c.kind == "" && strings.TrimSpace(line) != "" {
			c.kind = strings.Fields(line)[0]
			continue
		}
		switch {
		case groupLine.MatchString(line):
			groups = append(groups, groupLine.FindStringSubmatch(line)[1])
		case endLine.MatchString(line) && len(groups) > 0:
			groups = groups[:len(groups)-1]
		case edgeLine.MatchString(line):
			m := edgeLine.FindStringSubmatch(line)
			c.edges = append(c.edges, edge{from: m[1], to: m[3], label: m[2]})
		case nodeLine.MatchString(line):
			m := nodeLine.FindStringSubmatch(line)
			c.nodes[m[1]] = node{label: m[2], group: innermost(groups)}
		case styleLine.MatchString(line):
			m := styleLine.FindStringSubmatch(line)
			c.dashed[m[1]] = c.dashed[m[1]] || strings.Contains(m[2], "stroke-dasharray")
		case classLine.MatchString(line):
			m := classLine.FindStringSubmatch(line)
			classes[m[2]] = append(classes[m[2]], strings.Split(m[1], ",")...)
		case classDefLine.MatchString(line):
			m := classDefLine.FindStringSubmatch(line)
			dashedClass[m[1]] = strings.Contains(m[2], "stroke-dasharray")
		}
	}
	c.dashClasses(classes, dashedClass)
	return c
}

// innermost is the title of the innermost open subgraph, empty outside of one.
func innermost(groups []string) string {
	if len(groups) == 0 {
		return ""
	}
	return groups[len(groups)-1]
}

// dashClasses marks the nodes of each dashed class as dashed.
func (c chart) dashClasses(classes map[string][]string, dashedClass map[string]bool) {
	for class, ids := range classes {
		for _, id := range ids {
			c.dashed[id] = c.dashed[id] || dashedClass[class]
		}
	}
}

// nameOf is the name a node stands for: the first line of its label.
func nameOf(label string) string {
	label = strings.ReplaceAll(label, "<br>", "<br/>")
	return strings.TrimSpace(strings.SplitN(label, "<br/>", 2)[0])
}

// namedEdges are the edges of the charts as "<from>→<to>" by node name, each with the edge label after a tab.
func namedEdges(cs []chart) []string {
	var out []string
	for _, c := range cs {
		for _, e := range c.edges {
			out = append(out, nameOf(c.nodes[e.from].label)+"→"+nameOf(c.nodes[e.to].label)+"\t"+e.label)
		}
	}
	sort.Strings(out)
	return out
}

// hasEdge: one of the charts has an edge from a node named from to a node whose name contains to, with a label that
// contains label.
func hasEdge(cs []chart, from, to, label string) bool {
	for _, e := range namedEdges(cs) {
		names, edgeLabel, _ := strings.Cut(e, "\t")
		f, tt, _ := strings.Cut(names, "→")
		if f == from && strings.Contains(tt, to) && strings.Contains(edgeLabel, label) {
			return true
		}
	}
	return false
}
