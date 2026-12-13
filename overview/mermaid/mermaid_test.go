package mermaid_test

import (
	"strings"
	"testing"

	"github.com/ingogascher/go-service-kit/overview/mermaid"
)

// TC-037 — every diagram is a flowchart or an erDiagram; every label of a node or an edge is quoted, `"` as #quot;
// (S-066, S-067).
func TestDiagramTypesAndLabels(t *testing.T) {
	cases := []struct {
		label, want string
	}{
		{`/auth/users/{id}/role`, `"/auth/users/{id}/role"`},
		{`a "b"`, `"a #quot;b#quot;"`},
		{`x (y)`, `"x (y)"`},
		{`<z>`, `"<z>"`},
	}
	for _, tc := range cases {
		t.Run(tc.label, func(t *testing.T) {
			// given: a node and an edge with the label; a table with a relation of that label
			chart := mermaid.Flowchart{
				Nodes: []mermaid.Node{{ID: "n1", Label: tc.label}, {ID: "n2", Label: "ziel"}},
				Edges: []mermaid.Edge{{From: "n1", To: "n2", Label: tc.label}},
			}
			er := mermaid.ERDiagram{
				Tables: []mermaid.Table{
					{Name: "users", Columns: []mermaid.Column{{Name: "id", Type: "uuid", Key: "PK"}}},
					{Name: "sessions", Columns: []mermaid.Column{{Name: "user_id", Type: "uuid", Key: "FK"}}},
				},
				Relations: []mermaid.Relation{{From: "sessions", To: "users", Label: tc.label}},
			}

			// when
			blocks := append(chart.Blocks(), er.Block())

			// then
			flow, erd := blocks[0], blocks[len(blocks)-1]
			if kind := diagramType(flow); kind != "flowchart" {
				t.Errorf("flowchart starts with %q", kind)
			}
			if kind := diagramType(erd); kind != "erDiagram" {
				t.Errorf("ER diagram starts with %q", kind)
			}
			if !strings.Contains(flow, "["+tc.want+"]") {
				t.Errorf("node label not %s:\n%s", tc.want, flow)
			}
			if !strings.Contains(flow, "|"+tc.want+"|") {
				t.Errorf("edge label not %s:\n%s", tc.want, flow)
			}
			if !strings.Contains(erd, ": "+tc.want) {
				t.Errorf("relation label not %s:\n%s", tc.want, erd)
			}
		})
	}
}

// diagramType is the first word of a Mermaid block (without the fence).
func diagramType(block string) string {
	for _, line := range strings.Split(block, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "```") {
			continue
		}
		return strings.Fields(line)[0]
	}
	return ""
}
