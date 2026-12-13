package overview

import (
	"fmt"
	"strings"

	"github.com/ingogascher/go-service-kit/overview/mermaid"
)

// generatedNote stands on every page.
const generatedNote = "Erzeugt mit `make docs` — nicht von Hand ändern."

// The parts of a service page the umbrella reads (short profile, tests).
const (
	purposePrefix = "**Zweck:** "
	noDatabase    = "keine Datenbank"
	none          = "keine"
)

// servicePages are the pages of a Go service; the data model page only with a database (and the diagram given).
func servicePages(s serviceModel, dataModel string) map[string]string {
	pages := map[string]string{readmePage: serviceReadme(s)}
	if s.migrations.exist() {
		pages[dataModelFile] = dataModel
	}
	return pages
}

func serviceReadme(s serviceModel) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n\n%s%s\n\n%s\n\n", s.name, purposePrefix, s.purpose, generatedNote)
	b.WriteString("## Slices\n\n")
	if len(s.slices) == 0 {
		b.WriteString(none + "\n\n")
	} else {
		b.WriteString(joinBlocks(sliceChart(s.slices)) + "\n\n")
	}
	for _, sl := range s.slices {
		b.WriteString(sliceBlock(sl))
	}
	b.WriteString("## Wege\n\n" + routeTable(s.routes) + "\n")
	b.WriteString("## Events\n\n" + strings.TrimRight(eventsSection(s), "\n") + "\n\n")
	b.WriteString("## Datenbank\n\n" + databaseSection(s) + "\n\n")
	b.WriteString(testsSection(s.tests))
	return b.String()
}

// sliceChart: each slice with its edges to database, broker and Go building blocks.
func sliceChart(slices []sliceModel) mermaid.Flowchart {
	chart := mermaid.Flowchart{Direction: "LR"}
	targetID := map[string]string{}
	var targets []mermaid.Node
	for i, sl := range slices {
		id := fmt.Sprintf("s%d", i+1)
		chart.Nodes = append(chart.Nodes, mermaid.Node{ID: id, Label: sl.name, Group: "Slices"})
		for _, t := range sl.targets {
			if targetID[t] == "" {
				targetID[t] = fmt.Sprintf("t%d", len(targetID)+1)
				targets = append(targets, targetNode(targetID[t], t))
			}
			chart.Edges = append(chart.Edges, mermaid.Edge{From: id, To: targetID[t]})
		}
	}
	chart.Nodes = append(chart.Nodes, targets...)
	return chart
}

func targetNode(id, target string) mermaid.Node {
	switch target {
	case targetDatabase:
		return mermaid.Node{ID: id, Label: target, Shape: mermaid.Cylinder}
	case targetBroker:
		return mermaid.Node{ID: id, Label: target}
	}
	return mermaid.Node{ID: id, Label: target, Group: "Go-Bausteine"}
}

func joinBlocks(chart mermaid.Flowchart) string {
	blocks := chart.Blocks()
	if len(blocks) == 1 {
		return blocks[0]
	}
	for i := range blocks {
		blocks[i] = fmt.Sprintf("Teil %d von %d:\n\n%s", i+1, len(blocks), blocks[i])
	}
	return strings.Join(blocks, "\n\n")
}

// sliceBlock is the collapsible block of a slice.
func sliceBlock(sl sliceModel) string {
	var b strings.Builder
	fmt.Fprintf(&b, "<details>\n<summary><b>%s</b> — %s</summary>\n\n", sl.name, sl.sentence)
	if len(sl.routes) == 0 {
		b.WriteString("**Wege:** " + none + "\n\n")
	} else {
		b.WriteString("**Wege:**\n\n")
		for _, r := range sl.routes {
			fmt.Fprintf(&b, "- `%s %s` — %s\n", r.method, r.path, rolesText(r))
		}
		b.WriteString("\n")
	}
	b.WriteString("**Events:** " + listOr(eventNames(sl.events)) + "\n\n")
	b.WriteString("**Tabellen** (Näherung: Namen in den Zeichenketten des Codes): " + listOr(code(sl.tables)) + "\n\n")
	if len(sl.data) == 0 {
		b.WriteString("**Datenobjekte:** " + none + "\n\n")
	} else {
		b.WriteString("**Datenobjekte:**\n\n")
		for _, d := range sl.data {
			fmt.Fprintf(&b, "`%s`\n\n| Feld | Typ |\n|---|---|\n", d.name)
			for _, f := range d.fields {
				fmt.Fprintf(&b, "| %s | %s |\n", cell(f[0]), cell(f[1]))
			}
			b.WriteString("\n")
		}
	}
	b.WriteString("</details>\n\n")
	return b.String()
}

func eventNames(events []eventUse) []string {
	out := make([]string, len(events))
	for i, e := range events {
		out[i] = fmt.Sprintf("`%s` (%s)", e.name, e.direction())
	}
	return out
}

func code(names []string) []string {
	out := make([]string, len(names))
	for i, n := range names {
		out[i] = "`" + n + "`"
	}
	return out
}

func listOr(items []string) string {
	if len(items) == 0 {
		return none
	}
	return strings.Join(items, ", ")
}

// cell is a value in a Markdown table cell.
func cell(s string) string {
	return strings.ReplaceAll(s, "|", `\|`)
}

// gapNotInContract stands for a route the contract does not describe.
const gapNotInContract = "Lücke: nicht im Vertrag"

func routeTable(routes []route) string {
	if len(routes) == 0 {
		return none + "\n"
	}
	var b strings.Builder
	b.WriteString("| Methode | Pfad | Rollen | Beschreibung |\n|---|---|---|---|\n")
	for _, r := range routes {
		description := r.description
		if !r.inContract {
			description = gapNotInContract
		}
		fmt.Fprintf(&b, "| %s | %s | %s | %s |\n", r.method, cell(r.path), rolesText(r), cell(description))
	}
	return b.String()
}

// eventsSection: per event sent or received its fields from the schema of the contract.
func eventsSection(s serviceModel) string {
	if len(s.events) == 0 {
		return none + "\n"
	}
	var b strings.Builder
	for _, e := range s.events {
		fmt.Fprintf(&b, "### %s (%s)\n\n", e.name, e.direction())
		if !e.schema {
			b.WriteString(gapNoSchema + "\n\n")
			continue
		}
		b.WriteString("| Feld | Typ | Pflicht |\n|---|---|---|\n")
		for _, f := range e.fields {
			required := "nein"
			if f.required {
				required = "ja"
			}
			fmt.Fprintf(&b, "| %s | %s | %s |\n", cell(f.name), cell(f.typ), required)
		}
		b.WriteString("\n")
	}
	return b.String()
}

// gapNoSchema stands for an event without schema in the contract.
const gapNoSchema = "Lücke: kein Schema"

func databaseSection(s serviceModel) string {
	if !s.migrations.exist() {
		return noDatabase
	}
	return fmt.Sprintf("[Datenmodell](%s): %s — Stand nach allen Migrationen unter `%s/`.", dataModelFile,
		strings.Join(code(s.tables), ", "), s.migrations.dir)
}

// testsSection lists the tests with a test reference and names the place of the coverage report.
func testsSection(tests []testRef) string {
	var b strings.Builder
	b.WriteString("## Tests\n\n")
	if len(tests) == 0 {
		b.WriteString(none + "\n")
	}
	for _, t := range tests {
		fmt.Fprintf(&b, "- %s — `%s`\n", t.ref, t.place)
	}
	b.WriteString("\nAbdeckungsbericht je Slice: `.cover/index.html` nach `make tests` (nicht eingecheckt).\n")
	return b.String()
}
