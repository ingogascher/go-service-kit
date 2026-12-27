package overview_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/ingogascher/go-service-kit/overview"
)

// Labels merged from two Compose files come as a list (`docker compose config --no-interpolate`); the overview is the same.
func TestLabelsAsAList(t *testing.T) {
	// given: the overview of the fixture umbrella; then its Compose with the labels of the gateway as a list, a value with =
	root := umbrella(t)
	generate(t, root, overview.Umbrella)
	want := snapshot(t, root)
	sources := sourcesOf(t, root, overview.Umbrella)
	dir, file := filepath.Split(sources.Compose)
	replaceIn(t, dir, file, `"labels": { "overview.ebene": "Gateway" }`, `"labels": ["overview.ebene=Gateway", "rule=a=b", "flag"]`)

	// when
	err := overview.Generate(root, overview.Umbrella, sources)

	// then
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	if got := snapshot(t, root); !reflect.DeepEqual(got, want) {
		t.Errorf("the overview changed with the form of the labels")
	}
}

// TC-006 — a tag does not change the overview (S-007).
func TestTagDoesNotChangeTheOverview(t *testing.T) {
	// given: the fixture umbrella as a Git repository; its overview without a tag for comparison; then an annotated
	// tag v9.9.9 on HEAD naming a project in its message
	root := umbrella(t)
	git(t, root, "init", "-q", "-b", "main")
	git(t, root, "add", "-A")
	git(t, root, "commit", "-qm", "stand")
	generate(t, root, overview.Umbrella)
	without := snapshot(t, root)
	git(t, root, "tag", "-a", "v9.9.9", "-m", "Vorhaben 001")

	// when
	generate(t, root, overview.Umbrella)

	// then
	if with := snapshot(t, root); !reflect.DeepEqual(with, without) {
		t.Errorf("the overview changed with the tag")
	}
}

// TC-008 — entry page of an umbrella whose profile names no living specification (S-008, S-009, S-041).
func TestEntryWithoutLivingSpecification(t *testing.T) {
	// given: the fixture umbrella; its profile names no living specification
	root := umbrella(t)
	replaceIn(t, root, ".claude/devtools.md", "- Lebende Spezifikation: docs/spec\n", "")

	// when
	generate(t, root, overview.Umbrella)

	// then
	for _, target := range links(read(t, root, readme)) {
		if strings.Contains(target, "spec") || strings.Contains(target, "abdeckung") {
			t.Errorf("entry links %s", target)
		}
	}
	if _, err := os.Stat(filepath.Join(root, coveragePage)); err == nil {
		t.Errorf("%s written", coveragePage)
	}
}

// Result sections of ergebnis.md: filled, missing, the placeholder of the template.
const (
	resultFilled   = "## Ergebnis\nGebaut.\n\n| | |\n|---|---|\n| Committet | abc1234 |\n| Version getaggt, CI grün | %s |\n"
	resultTemplate = "## Ergebnis\n<Was gebaut wurde.>\n\n| | |\n|---|---|\n" +
		"| Version getaggt, CI grün | <je Repo: vX.Y.Z (Art) + Lauf / entfällt — keine CI / nur Doku geändert> |\n"
	versionTemplate = "<je Repo: vX.Y.Z (Art) + Lauf / entfällt — keine CI / nur Doku geändert>"
)

// project writes docs/vorhaben/<nnn>-p<nnn>/ergebnis.md with the result section of the case.
func project(t *testing.T, root string, n int, result string) {
	t.Helper()
	write(t, root, fmt.Sprintf("docs/vorhaben/%03d-p%03d/ergebnis.md", n, n),
		fmt.Sprintf("# %03d — Ergebnis\n\n## Stand\nAbgeschlossen.\n\n", n)+result)
}

// TC-009 — "Zuletzt geändert": the five last finished projects, highest numbers first, with their versions (S-011).
func TestLastChanged(t *testing.T) {
	filled := func(n int) string {
		return fmt.Sprintf(resultFilled, fmt.Sprintf("v0.%d.0 (minor) + Lauf %d", n, 100+n))
	}
	cases := []struct {
		name     string
		count    int
		result   map[int]string // differs from filled(n)
		want     []int
		versions map[int][]string // per listed project: what its line names; "ohne Version" included
		notWant  map[int]string
	}{
		{"001–007, all finished", 7, nil, []int{7, 6, 5, 4, 3},
			map[int][]string{7: {"v0.7.0"}, 6: {"v0.6.0"}, 5: {"v0.5.0"}, 4: {"v0.4.0"}, 3: {"v0.3.0"}}, nil},
		{"007 without result section", 7, map[int]string{7: ""}, []int{6, 5, 4, 3, 2}, nil, nil},
		{"007 with the placeholder of the template", 7, map[int]string{7: resultTemplate}, []int{6, 5, 4, 3, 2}, nil, nil},
		{"002 without a version", 3, map[int]string{2: fmt.Sprintf(resultFilled, "entfällt — nur Doku geändert")}, []int{3, 2, 1},
			map[int][]string{2: {"ohne Version"}}, nil},
		{"002 with two versions and a run", 3, map[int]string{2: fmt.Sprintf(resultFilled, "devtools-v5.1.0, devtools-multirepo-v1.3.0, Lauf 4841 grün")},
			[]int{3, 2, 1}, map[int][]string{2: {"devtools-v5.1.0", "devtools-multirepo-v1.3.0"}}, map[int]string{2: "4841"}},
		{"003 with the placeholder in the version line", 3, map[int]string{3: fmt.Sprintf(resultFilled, versionTemplate)}, []int{3, 2, 1},
			map[int][]string{3: {"ohne Version"}}, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: the projects of the case in the fixture umbrella
			root := umbrella(t)
			for n := 1; n <= tc.count; n++ {
				result, differs := tc.result[n]
				if !differs {
					result = filled(n)
				}
				project(t, root, n, result)
			}

			// when
			generate(t, root, overview.Umbrella)

			// then
			items := linesWith(section(read(t, root, readme), "Zuletzt geändert"), "ergebnis.md")
			if got := listedProjects(items); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("projects %v, want %v:\n%s", got, tc.want, strings.Join(items, "\n"))
			}
			for i, n := range tc.want {
				checkItem(t, items[i], n, tc.versions[n], tc.notWant[n])
			}
		})
	}
}

var projectLink = regexp.MustCompile(`\]\([^)]*?(\d{3})-p\d{3}/ergebnis\.md\)`)

// listedProjects are the numbers of the projects the items link, in order.
func listedProjects(items []string) []int {
	var out []int
	for _, item := range items {
		if m := projectLink.FindStringSubmatch(item); m != nil {
			var n int
			_, _ = fmt.Sscanf(m[1], "%d", &n)
			out = append(out, n)
		}
	}
	return out
}

func checkItem(t *testing.T, item string, n int, want []string, notWant string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(item, w) {
			t.Errorf("%03d: %q missing in %q", n, w, item)
		}
	}
	if notWant != "" && strings.Contains(item, notWant) {
		t.Errorf("%03d: %q in %q", n, notWant, item)
	}
}

// TC-021 — the umbrella reads the overview of a service, not its code (S-030).
func TestUmbrellaReadsNoServiceCode(t *testing.T) {
	cases := []struct {
		name        string
		change      func(t *testing.T, service string)
		wantChanged bool
	}{
		{"a .go file (new route), overview of the service not generated again", func(t *testing.T, service string) {
			replaceIn(t, service, "internal/app/app.go", "\t\t{Pattern: \"GET /sessions\"",
				"\t\t{Pattern: \"DELETE /orders\", Roles: tokencheck.AllRoles, Handler: orders.List(pool)},\n\t\t{Pattern: \"GET /sessions\"")
		}, false},
		{"generated overview of the service (new slice)", func(t *testing.T, service string) {
			write(t, service, "internal/features/refunds/refunds.go", "// Package refunds pays money back.\npackage refunds\n")
			generate(t, service, overview.Service)
		}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: the fixture umbrella with its overview; the change in service-a
			root := umbrella(t)
			generate(t, root, overview.Umbrella)
			before := snapshot(t, root)
			tc.change(t, filepath.Join(root, "modules/service-a"))

			// when
			generate(t, root, overview.Umbrella)

			// then
			if changed := !reflect.DeepEqual(snapshot(t, root), before); changed != tc.wantChanged {
				t.Errorf("overview of the umbrella changed: %v, want %v", changed, tc.wantChanged)
			}
		})
	}
}

// TC-023 — data flows: HTTP through the gateway, events through RabbitMQ, each service to its database (S-037, S-038,
// S-039).
func TestDataFlows(t *testing.T) {
	cases := []struct {
		name            string
		gatewayOverview bool
	}{
		{"gateway with overview", true},
		{"gateway without generated overview", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: gateway routes /a/ to service-a; registry x.v1 from service-a to service-b; service-a with
			// database, service-b without
			root := umbrella(t)
			if !tc.gatewayOverview {
				if err := os.RemoveAll(filepath.Join(root, "modules/gateway", overviewDir)); err != nil {
					t.Fatal(err)
				}
			}

			// when
			generate(t, root, overview.Umbrella)

			// then
			page := read(t, root, dataFlows)
			cs := charts(page)
			if tc.gatewayOverview && (!hasEdge(cs, "Eingang", "gateway", "") || !hasEdge(cs, "gateway", "service-a", "")) {
				t.Errorf("no HTTP flow entrance → gateway → service-a: %q", namedEdges(cs))
			}
			if !tc.gatewayOverview && (!strings.Contains(page, "Lücke: Gateway ohne Übersicht") || hasEdge(cs, "gateway", "service-a", "")) {
				t.Errorf("HTTP flows instead of the gap: %q", namedEdges(cs))
			}
			if !hasEdge(cs, "service-a", "RabbitMQ", "x.v1") || !hasEdge(cs, "RabbitMQ", "service-b", "x.v1") {
				t.Errorf("no event flow service-a → RabbitMQ → service-b with x.v1: %q", namedEdges(cs))
			}
			if !hasEdge(cs, "service-a", "Datenbank", "") {
				t.Errorf("no flow service-a → its database: %q", namedEdges(cs))
			}
			if hasEdge(cs, "service-b", "Datenbank", "") {
				t.Errorf("flow service-b → database: %q", namedEdges(cs))
			}
		})
	}
}

// TC-024 — short profiles below the service map (S-040).
func TestShortProfiles(t *testing.T) {
	// given: service-a with overview, slices and database, https URL and branch develop; service-b without generated
	// overview; gateway with overview, SSH URL and no branch; service-c with overview, ssh:// URL and no branch;
	// service-d with overview, ssh:// URL with port and no branch; service-e with overview, relative URL and no branch,
	// the umbrella with the remote origin git@github.com:o/umbrella.git
	root := umbrella(t)
	write(t, filepath.Join(root, ".git"), "config", "[remote \"origin\"]\n\turl = git@github.com:o/umbrella.git\n")
	if err := os.RemoveAll(filepath.Join(root, "modules/service-b", overviewDir)); err != nil {
		t.Fatal(err)
	}
	compose := withBuiltServices(t, root, map[string]string{"service-c": "ssh://git@github.com/o/c.git",
		"service-d": "ssh://git@github.com:22/o/d.git", "service-e": "../e.git"})

	// when
	if err := overview.Generate(root, overview.Umbrella, overview.Sources{Compose: compose}); err != nil {
		t.Fatal(err)
	}

	// then
	page := read(t, root, serviceMap)
	a, b, gw, sc := details(page, "service-a"), details(page, "service-b"), details(page, "gateway"), details(page, "service-c")
	sd, se := details(page, "service-d"), details(page, "service-e")
	checks := []struct {
		what string
		ok   bool
	}{
		{"service-a: sentence", strings.Contains(a, "runs the shop.")},
		{"service-a: slices", containsWord(a, "orders") && containsWord(a, "notify") && containsWord(a, "sessionlist")},
		{"service-a: database", strings.Contains(a, "Datenbank") && !strings.Contains(a, "keine Datenbank")},
		{"service-a: link", strings.Contains(a, "https://github.com/o/a/blob/develop/docs/overview/README.md")},
		{"service-b: keine Übersicht, no link", strings.Contains(b, "keine Übersicht") && !strings.Contains(b, "https://")},
		{"gateway: sentence", strings.Contains(gw, "Lücke: kein Paketkommentar")},
		{"gateway: link", strings.Contains(gw, "https://github.com/o/gw/blob/main/docs/overview/README.md")},
		{"gateway: no slices, no database", !strings.Contains(gw, "Slices") && !strings.Contains(gw, "Datenbank")},
		{"service-c: link", strings.Contains(sc, "https://github.com/o/c/blob/main/docs/overview/README.md")},
		{"service-d: link", strings.Contains(sd, "https://github.com/o/d/blob/main/docs/overview/README.md")},
		{"service-e: link", strings.Contains(se, "https://github.com/o/e/blob/main/docs/overview/README.md")},
	}
	for _, c := range checks {
		if !c.ok {
			t.Errorf("%s:\n%s\n---\n%s\n---\n%s\n---\n%s\n---\n%s\n---\n%s", c.what, a, b, gw, sc, sd, se)
		}
	}
}

// withBuiltServices adds a submodule modules/<name> with the given URL per entry (name → URL) to the fixture umbrella
// — a copy of the plain fixture with its generated overview — and returns the resolved Compose configuration of the
// fixture with a service <name> built from each.
func withBuiltServices(t *testing.T, root string, urls map[string]string) string {
	t.Helper()
	var config map[string]any
	if err := json.Unmarshal([]byte(strings.ReplaceAll(read(t, ".", umbrellaComp), "@ROOT@", root)), &config); err != nil {
		t.Fatal(err)
	}
	for name, url := range urls {
		dir := filepath.Join(root, "modules", name)
		copyTree(t, filepath.Join("testdata", plainFixture), dir)
		generate(t, dir, overview.Service)
		gitmodules := read(t, root, ".gitmodules")
		write(t, root, ".gitmodules", gitmodules+fmt.Sprintf("[submodule \"modules/%s\"]\n\tpath = modules/%s\n\turl = %s\n", name, name, url))
		config["services"].(map[string]any)[name] = map[string]any{"build": map[string]any{"context": dir, "dockerfile": "Dockerfile"}}
	}
	raw, err := json.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "compose.json")
	write(t, filepath.Dir(path), "compose.json", string(raw))
	return path
}

// TC-025 — coverage of the requirements of the living specification (S-041, S-043).
func TestRequirementCoverage(t *testing.T) {
	// given: the living specification (001 S-001, 001 S-002, 001 S-003, 001 S-004, 002 S-001 and a requirement from
	// 001 S-001 and 003 S-001); test cases of 001 (TC-001 covers S-001, TC-002 S-002, S-003 by a reference, S-004 by a
	// reference in the columns positiv and schon geprüft durch) and of 003 (TC-001 covers S-001); the umbrella test
	// tc_001_001; service-a lists
	// 001 TC-001
	root := umbrella(t)
	write(t, root, "docs/vorhaben/001-p001/testfaelle.md", "# 001 — Testfälle\n\n## Abdeckung\n\n"+
		"| Spec | positiv | negativ | schon geprüft durch |\n|---|---|---|---|\n"+
		"| S-001 | TC-001 | entfällt, keine Bedingung | — |\n| S-002 | TC-002 | entfällt, keine Bedingung | — |\n"+
		"| S-003 | — | — | zentral: Lauf X |\n| S-004 | Gate-Lauf | entfällt, keine Bedingung | Gate-Lauf |\n\n"+
		"## TC-001 — anlegen\n- **Deckt ab:** S-001\n\n## TC-002 — ansehen\n- **Deckt ab:** S-002\n")
	write(t, root, "docs/vorhaben/003-p003/testfaelle.md", "# 003 — Testfälle\n\n## Abdeckung\n\n"+
		"| Spec | positiv | negativ | schon geprüft durch |\n|---|---|---|---|\n"+
		"| S-001 | TC-001 | entfällt, keine Bedingung | — |\n\n## TC-001 — ändern\n- **Deckt ab:** S-001\n")
	replaceIn(t, root, "docs/spec/bestellungen.md", "### Bestellung löschen",
		"### Bestellung ändern\nEin Kunde ändert eine Bestellung.\nHerkunft: 001 S-001 (Rest), 003 S-001\n\n### Bestellung löschen")
	replaceIn(t, root, "docs/spec/bestellungen.md", "### Bestellung löschen",
		"### Bestellung im Gate geprüft\nJede Bestellung hat ein Datum.\nHerkunft: 001 S-004\n\n### Bestellung löschen")
	service := filepath.Join(root, "modules/service-a")
	write(t, service, "tests/unit/orders_test.go", "package unit\n\nimport \"testing\"\n\n// 001 TC-001 — anlegen\nfunc TestCreate(t *testing.T) {}\n")
	generate(t, service, overview.Service)

	// when
	generate(t, root, overview.Umbrella)

	// then
	page := read(t, root, coveragePage)
	cases := []struct {
		requirement, origin string
		want                []string
	}{
		{"Bestellung anlegen", "001 S-001", []string{"TC-001", "bestellung.sh", "orders_test.go"}},
		{"Bestellung ansehen", "001 S-002", []string{"TC-002", "ohne Test"}},
		{"Bestellung zentral geprüft", "001 S-003", []string{"zentral: Lauf X"}},
		{"Bestellung im Gate geprüft", "001 S-004", []string{"Gate-Lauf"}},
		{"Bestellung löschen", "002 S-001", []string{"ohne Testfall"}},
		{"Bestellung ändern", "001 S-001", []string{"TC-001", "bestellung.sh", "orders_test.go"}},
		{"Bestellung ändern", "003 S-001", []string{"TC-001", "ohne Test"}},
	}
	for _, c := range cases {
		lines := strings.Join(linesWith(section(page, c.requirement), c.origin), "\n")
		for _, w := range c.want {
			if !strings.Contains(lines, w) {
				t.Errorf("%s, %s: %q missing in %q", c.requirement, c.origin, w, lines)
			}
		}
	}
	gate := strings.Join(linesWith(section(page, "Bestellung im Gate geprüft"), "001 S-004"), "\n")
	if strings.Count(gate, "Gate-Lauf") != 1 {
		t.Errorf("001 S-004: \"Gate-Lauf\" not exactly once in %q", gate)
	}
}

// TC-038 — size limits of a diagram: the service map is split; every service once, every edge once (S-068).
func TestServiceMapSplitsAtTheLimits(t *testing.T) {
	cases := []struct {
		name      string
		services  int
		nameWidth int
		wantOne   bool
	}{
		{"500 start dependencies", 501, 4, true},
		{"501 start dependencies", 502, 4, false},
		{"300 services with long names, over 50,000 characters", 300, 200, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: a Compose configuration without volumes and networks, each service depending on the next
			root := umbrella(t)
			names, compose := chainCompose(t, tc.services, tc.nameWidth)

			// when
			err := overview.Generate(root, overview.Umbrella, overview.Sources{Compose: compose})

			// then
			if err != nil {
				t.Fatal(err)
			}
			cs := charts(section(read(t, root, serviceMap), "Dienste"))
			if tc.wantOne != (len(cs) == 1) {
				t.Fatalf("%d diagrams, want one: %v", len(cs), tc.wantOne)
			}
			for i, c := range cs {
				if len(c.edges) > 500 || len(c.text) > 50000 {
					t.Errorf("diagram %d: %d edges, %d characters", i+1, len(c.edges), len(c.text))
				}
			}
			checkSplit(t, cs, names)
		})
	}
}

// chainCompose writes a resolved Compose configuration of n services, service i depending on service i+1, with names
// of the given width; it returns the names and the path.
func chainCompose(t *testing.T, n, width int) ([]string, string) {
	t.Helper()
	names := make([]string, n)
	var services []string
	for i := range names {
		names[i] = fmt.Sprintf("s%0*d", width-1, i)
	}
	for i, name := range names {
		dep := ""
		if i+1 < n {
			dep = fmt.Sprintf(`, "depends_on": {%q: {"condition": "service_started", "required": true}}`, names[i+1])
		}
		services = append(services, fmt.Sprintf(`%q: {"image": "busybox:1.37.0"%s}`, name, dep))
	}
	path := filepath.Join(t.TempDir(), "compose.json")
	write(t, filepath.Dir(path), "compose.json", `{"name": "gross", "services": {`+strings.Join(services, ", ")+`}}`)
	return names, path
}

// checkSplit: every service is its own node exactly once; every dependency is exactly one edge, in the part of its
// start node, its end node there its own node or a reference (label "→ …") to it.
func checkSplit(t *testing.T, cs []chart, names []string) {
	t.Helper()
	own := map[string]int{}
	edges := map[string]int{}
	for i, c := range cs {
		for _, n := range c.nodes {
			if !strings.HasPrefix(nameOf(n.label), "→") {
				own[nameOf(n.label)]++
			}
		}
		for _, e := range c.edges {
			from, to := nameOf(c.nodes[e.from].label), nameOf(c.nodes[e.to].label)
			if strings.HasPrefix(from, "→") {
				t.Errorf("diagram %d: edge starts at a reference %s", i+1, from)
			}
			to = strings.TrimSpace(strings.TrimPrefix(to, "→"))
			to, _, _ = strings.Cut(to, " ")
			edges[pairKey(from, to)]++
		}
	}
	for i, name := range names {
		if own[name] != 1 {
			t.Errorf("%s is its own node %d times", name, own[name])
		}
		if i+1 < len(names) && edges[pairKey(name, names[i+1])] != 1 {
			t.Errorf("edge %s – %s %d times", name, names[i+1], edges[pairKey(name, names[i+1])])
		}
	}
}

func pairKey(a, b string) string {
	if a > b {
		a, b = b, a
	}
	return a + "|" + b
}
