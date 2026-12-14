package overview

import (
	"fmt"
	"io/fs"
	"strings"
)

// The access of a gateway route as the overview names it; a route with roles names them.
const (
	accessPublic = "öffentlich"
	accessToken  = "Token"
)

// gatewayPages are the pages of the gateway: its purpose, its routes with target, access and exceptions, its tests.
func gatewayPages(fsys fs.FS) map[string]string {
	name := commandName(fsys)
	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n\n%s%s\n\n%s\n\n", name, purposePrefix, sentence(packageComment(fsys, "cmd/"+name)), generatedNote)
	b.WriteString("## Wege\n\nJeder Weg der Wegetabelle mit Ziel-Service. Zugang: „öffentlich“ ohne Token; „Token“: das Gateway lässt " +
		"ihn nur mit gültigem Token durch; Rollennamen: nur mit einer dieser Rollen. Ausnahmen: was der Weg anders als " +
		"die übrigen Wege einstellt.\n\n")
	routes := gatewayRoutes(fsys)
	if len(routes) == 0 {
		b.WriteString(none + "\n")
	} else {
		b.WriteString("| Methode | Pfad | Ziel | Zugang | Ausnahmen |\n|---|---|---|---|---|\n")
		for _, r := range routes {
			exceptions := "—"
			if len(r.exceptions) > 0 {
				exceptions = strings.Join(r.exceptions, "; ")
			}
			fmt.Fprintf(&b, "| %s | %s | %s | %s | %s |\n", r.method, cell(r.path), cell(r.upstream), r.accessText(), cell(exceptions))
		}
	}
	b.WriteString("\n" + testsSection(findTests(fsys, "schemas")))
	return map[string]string{readmePage: b.String()}
}
