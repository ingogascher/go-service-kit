package overview

import (
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"sort"
	"strings"
	"unicode"
)

// The places the entry of the umbrella links for operation.
const (
	projectGuide       = "docs/web-microservices.md"
	projectGuideBackup = "Backup und Restore"
	observabilityGuide = "observability/README.md"
	observabilityAlarm = "Alarme"
	grafanaServiceMap  = "http://127.0.0.1:8080/admin/grafana/explore" // gateway of the host, default GATEWAY_PORT of the template
	lastChangedCount   = 5
)

// entryPage is the entry of the umbrella: its pages, the living specification and the ADRs, the last finished
// projects and links for operation.
func entryPage(fsys fs.FS, m umbrellaModel) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Übersicht\n\n%s\n\n## Seiten\n\n", generatedNote)
	b.WriteString("- [Service Map](" + serviceMapFile + ") — Dienste nach Ebenen, Netze, Volumes, Startabhängigkeiten, Kurzprofile der Services\n")
	b.WriteString("- [Datenflüsse](" + dataFlowsFile + ") — HTTP über das Gateway, Events über RabbitMQ, Datenbanken\n")
	if m.profile.livingSpec != "" {
		fmt.Fprintf(&b, "- [Anforderungsabdeckung](%s) — je Anforderung Testfälle und Tests\n",
			fromOverview(path.Join(m.profile.livingSpec, coverageFile)))
		fmt.Fprintf(&b, "- [Lebende Spezifikation](%s) — was heute gilt\n", fromOverview(path.Join(m.profile.livingSpec, readmePage)))
	}
	fmt.Fprintf(&b, "- [Architekturentscheidungen](%s) — warum es so ist\n", fromOverview(path.Join(m.profile.adrDir, readmePage)))
	b.WriteString("\n## Zuletzt geändert\n\n" + lastChanged(fsys, m.profile.projects) + "\n## Betrieb\n\n")
	fmt.Fprintf(&b, "- [Backup und Restore](%s)\n", fromOverview(anchored(fsys, projectGuide, projectGuideBackup)))
	fmt.Fprintf(&b, "- [Alarme](%s)\n", fromOverview(anchored(fsys, observabilityGuide, observabilityAlarm)))
	fmt.Fprintf(&b, "- [Service-Graph in Grafana](%s) (Explore → Tempo → Service Map) — über das Gateway mit der Rolle `admin`; im Betrieb unter der Projektadresse + `/admin/grafana/`\n",
		grafanaServiceMap)
	return b.String()
}

// fromOverview is the link from a page under docs/overview/ to a file of the repository.
func fromOverview(file string) string {
	return "../../" + file
}

// anchored is the file with the GitHub anchor of its first heading that starts with title (the file alone without
// such a heading).
func anchored(fsys fs.FS, file, title string) string {
	raw, _ := fs.ReadFile(fsys, file)
	for _, line := range strings.Split(string(raw), "\n") {
		heading := strings.TrimSpace(strings.TrimLeft(line, "#"))
		if strings.HasPrefix(line, "#") && strings.HasPrefix(heading, title) {
			return file + "#" + githubAnchor(heading)
		}
	}
	return file
}

// githubAnchor is the anchor GitHub gives a heading: lower case, without punctuation, spaces as hyphens.
func githubAnchor(heading string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(heading) {
		switch {
		case r == ' ':
			b.WriteRune('-')
		case r == '-' || r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(r)
		}
	}
	return b.String()
}

var (
	projectDir   = regexp.MustCompile(`^(\d{3})-`)
	versionToken = regexp.MustCompile(`(?:^|[^\w.-])((?:[A-Za-z0-9][\w-]*-)?v\d+\.\d+\.\d+)\b`)
)

// finishedProject is a project whose ergebnis.md has a filled section Ergebnis.
type finishedProject struct {
	dir      string
	versions []string
}

// lastChanged lists the last finished projects, highest numbers first, each with its versions.
func lastChanged(fsys fs.FS, projects string) string {
	var finished []finishedProject
	for _, dir := range subdirs(fsys, projects) {
		if !projectDir.MatchString(dir) {
			continue
		}
		raw, err := fs.ReadFile(fsys, path.Join(projects, dir, "ergebnis.md"))
		if err != nil {
			continue
		}
		if result := markdownSection(string(raw), "Ergebnis"); filled(result) {
			finished = append(finished, finishedProject{dir: dir, versions: versions(result)})
		}
	}
	sort.Slice(finished, func(i, j int) bool { return finished[i].dir > finished[j].dir })
	if len(finished) > lastChangedCount {
		finished = finished[:lastChangedCount]
	}
	if len(finished) == 0 {
		return none + "\n"
	}
	var b strings.Builder
	for _, p := range finished {
		version := "ohne Version"
		if len(p.versions) > 0 {
			version = strings.Join(p.versions, ", ")
		}
		fmt.Fprintf(&b, "- [%s](%s) — %s\n", p.dir, fromOverview(path.Join(projects, p.dir, "ergebnis.md")), version)
	}
	return b.String()
}

// filled: the section has content that is not the placeholder of the template.
func filled(result string) bool {
	for _, line := range strings.Split(result, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		return line != "<Was gebaut wurde.>"
	}
	return false
}

// versions are the versions [<name>-]vX.Y.Z of the line "Version getaggt"; nothing else of that line.
func versions(result string) []string {
	for _, line := range strings.Split(result, "\n") {
		cells := strings.Split(strings.Trim(strings.TrimSpace(line), "|"), "|")
		if len(cells) < 2 || !strings.HasPrefix(strings.TrimSpace(cells[0]), "Version getaggt") {
			continue
		}
		var out []string
		for _, m := range versionToken.FindAllStringSubmatch(strings.Join(cells[1:], "|"), -1) {
			out = append(out, m[1])
		}
		return out
	}
	return nil
}
