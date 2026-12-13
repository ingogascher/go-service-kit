package overview

import (
	"fmt"
	"io/fs"
	"strings"
)

// The access of a gateway route as the overview names it.
const (
	accessPublic = "öffentlich"
	accessToken  = "Token"
)

// gatewayPages are the pages of the gateway: its purpose, its routes with target and access, its tests.
func gatewayPages(fsys fs.FS) map[string]string {
	name := commandName(fsys)
	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n\n%s%s\n\n%s\n\n", name, purposePrefix, sentence(packageComment(fsys, "cmd/"+name)), generatedNote)
	b.WriteString("## Wege\n\nJeder Weg der Wegetabelle mit Ziel-Service; „Token“: das Gateway lässt ihn nur mit gültigem Token durch.\n\n")
	routes := gatewayRoutes(fsys)
	if len(routes) == 0 {
		b.WriteString(none + "\n")
	} else {
		b.WriteString("| Methode | Pfad | Ziel | Zugang |\n|---|---|---|---|\n")
		for _, r := range routes {
			access := accessToken
			if r.public {
				access = accessPublic
			}
			fmt.Fprintf(&b, "| %s | %s | %s | %s |\n", r.method, cell(r.path), cell(r.upstream), access)
		}
	}
	b.WriteString("\n" + testsSection(findTests(fsys, "schemas")))
	return map[string]string{readmePage: b.String()}
}
