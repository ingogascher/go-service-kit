// Package mermaid writes the diagrams of the overview as Mermaid blocks (flowchart and erDiagram) that GitHub renders:
// every label quoted, and no diagram above the limits of Mermaid.
package mermaid

import (
	"fmt"
	"regexp"
	"strings"
)

// The limits of Mermaid (maxTextSize, maxEdges): a diagram above them does not render.
const (
	maxChars = 50000
	maxEdges = 500
)

// Shape is the shape of a node.
type Shape int

// The shapes of a node.
const (
	Box      Shape = iota // a service, a slice
	Cylinder              // a database, a volume
)

// Node is a node of a flowchart.
type Node struct {
	ID     string
	Label  string
	Group  string // title of the subgraph; empty: none
	Dashed bool
	Shape  Shape
}

// Edge is an edge of a flowchart.
type Edge struct {
	From, To, Label string
	Undirected      bool // a line without arrow (a volume mounted by a service)
}

// Flowchart is a flowchart.
type Flowchart struct {
	Direction string // TB (default) or LR
	Nodes     []Node
	Edges     []Edge
}

// Blocks are the Mermaid blocks of the chart, as many as the limits need. A part holds whole nodes; an edge stands in
// the part of its start node, its end node there as a reference ("→ name") when it lies in another part.
func (f Flowchart) Blocks() []string {
	l := newLayout(f)
	parts := l.split()
	partOf := map[int]int{}
	for p, nodes := range parts {
		for _, n := range nodes {
			partOf[n] = p
		}
	}
	blocks := make([]string, len(parts))
	for p, nodes := range parts {
		body, _ := l.render(nodes, func(n int) int { return partOf[n] + 1 })
		blocks[p] = fence(body)
	}
	return blocks
}

// layout splits and renders a flowchart.
type layout struct {
	f        Flowchart
	outgoing [][]int // per node the indexes of its edges
	index    map[string]int
}

func newLayout(f Flowchart) layout {
	l := layout{f: f, outgoing: make([][]int, len(f.Nodes)), index: map[string]int{}}
	for i, n := range f.Nodes {
		l.index[n.ID] = i
	}
	for i, e := range f.Edges {
		if from, ok := l.index[e.From]; ok {
			l.outgoing[from] = append(l.outgoing[from], i)
		}
	}
	return l
}

// split puts the nodes in order into parts, a new part as soon as the next node would break a limit.
func (l layout) split() [][]int {
	var parts [][]int
	var current []int
	unknownPart := func(int) int { return 999 } // the widest part number a reference may name
	for i := range l.f.Nodes {
		next := append(append([]int{}, current...), i)
		if len(current) > 0 && !fits(l.render(next, unknownPart)) {
			parts = append(parts, current)
			current = []int{i}
			continue
		}
		current = next
	}
	return append(parts, current)
}

func fits(body string, edges int) bool {
	return len(body) < maxChars && edges <= maxEdges
}

// render is the body of the block of a part (without fence) and its number of edges; partNumber names the part of a
// node outside of it.
func (l layout) render(nodes []int, partNumber func(int) int) (string, int) {
	inPart := map[int]bool{}
	for _, n := range nodes {
		inPart[n] = true
	}
	var b strings.Builder
	b.WriteString("flowchart " + direction(l.f.Direction) + "\n")
	l.writeGroups(&b, nodes)
	edges := 0
	referenced := map[int]bool{}
	var edgeLines strings.Builder
	for _, n := range nodes {
		for _, e := range l.outgoing[n] {
			edge := l.f.Edges[e]
			to, known := l.index[edge.To]
			if !known {
				continue
			}
			target := edge.To
			if !inPart[to] {
				target = referenceID(edge.To)
				if !referenced[to] {
					referenced[to] = true
					fmt.Fprintf(&b, "    %s[%s]\n", target,
						quote("→ "+name(l.f.Nodes[to].Label)+"<br/>siehe Teil "+fmt.Sprint(partNumber(to))))
				}
			}
			edgeLines.WriteString("    " + edgeLine(edge.From, target, edge) + "\n")
			edges++
		}
	}
	b.WriteString(edgeLines.String())
	for _, n := range nodes {
		if l.f.Nodes[n].Dashed {
			fmt.Fprintf(&b, "    style %s stroke-dasharray: 5 5\n", l.f.Nodes[n].ID)
		}
	}
	return b.String(), edges
}

// writeGroups writes the nodes of a part: each group as a subgraph (in the order the groups first appear), the
// nodes without group after them.
func (l layout) writeGroups(b *strings.Builder, nodes []int) {
	var order []string
	members := map[string][]int{}
	for _, n := range nodes {
		g := l.f.Nodes[n].Group
		if _, seen := members[g]; !seen {
			order = append(order, g)
		}
		members[g] = append(members[g], n)
	}
	for i, g := range order {
		if g == "" {
			continue
		}
		fmt.Fprintf(b, "    subgraph g%d [%s]\n", i+1, quote(g))
		for _, n := range members[g] {
			b.WriteString("        " + nodeLine(l.f.Nodes[n]) + "\n")
		}
		b.WriteString("    end\n")
	}
	for _, n := range members[""] {
		b.WriteString("    " + nodeLine(l.f.Nodes[n]) + "\n")
	}
}

func direction(d string) string {
	if d == "" {
		return "TB"
	}
	return d
}

func nodeLine(n Node) string {
	if n.Shape == Cylinder {
		return n.ID + "[(" + quote(n.Label) + ")]"
	}
	return n.ID + "[" + quote(n.Label) + "]"
}

func edgeLine(from, to string, e Edge) string {
	arrow := "-->"
	if e.Undirected {
		arrow = "---"
	}
	if e.Label == "" {
		return from + " " + arrow + " " + to
	}
	return from + " " + arrow + "|" + quote(e.Label) + "| " + to
}

// referenceID is the ID of the reference to a node of another part.
func referenceID(id string) string { return "ref_" + id }

// name is the first line of a label.
func name(label string) string {
	first, _, _ := strings.Cut(label, "<br/>")
	return first
}

// quote is a label in quotes; a quote inside is #quot;.
func quote(label string) string {
	return `"` + strings.ReplaceAll(label, `"`, "#quot;") + `"`
}

func fence(body string) string {
	return "```mermaid\n" + body + "```"
}

// Column is a column of a table; Key is "PK", "FK", "UK", a combination ("PK, FK") or empty.
type Column struct {
	Name, Type, Key string
}

// Table is a table of an ER diagram.
type Table struct {
	Name    string
	Columns []Column
}

// Relation is a relation between two tables: many rows of From refer to one row of To.
type Relation struct {
	From, To, Label string
}

// ERDiagram is an entity relationship diagram.
type ERDiagram struct {
	Tables    []Table
	Relations []Relation
}

// Block is the Mermaid block of the diagram.
func (d ERDiagram) Block() string {
	var b strings.Builder
	b.WriteString("erDiagram\n")
	for _, t := range d.Tables {
		b.WriteString("    " + word(t.Name) + " {\n")
		for _, c := range t.Columns {
			line := word(c.Type) + " " + word(c.Name)
			if c.Key != "" {
				line += " " + c.Key
			}
			b.WriteString("        " + line + "\n")
		}
		b.WriteString("    }\n")
	}
	for _, r := range d.Relations {
		fmt.Fprintf(&b, "    %s }o--|| %s : %s\n", word(r.From), word(r.To), quote(r.Label))
	}
	return fence(b.String())
}

var notInWord = regexp.MustCompile(`[^A-Za-z0-9_\-\[\]()]+`)

// word is a name or type of an ER diagram as one word Mermaid accepts ("timestamp with time zone" →
// "timestamp_with_time_zone").
func word(s string) string {
	return strings.Trim(notInWord.ReplaceAllString(s, "_"), "_")
}
