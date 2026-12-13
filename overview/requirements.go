package overview

import (
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"strings"
)

// coverageFile is the page of the coverage of the requirements, next to the living specification.
const coverageFile = "abdeckung.md"

// notRequirements are the files of the living specification that hold no requirements.
var notRequirements = map[string]bool{readmePage: true, coverageFile: true, "nicht-aufgenommen.md": true}

var (
	originRef   = regexp.MustCompile(`(\d{3}) S-(\d{3,})`)
	tcHeading   = regexp.MustCompile(`^## (TC-\d{3,})\b`)
	testCase    = regexp.MustCompile(`TC-\d{3,}`)
	coversLine  = regexp.MustCompile(`^- \*\*Deckt ab:\*\*(.*)$`)
	requirement = regexp.MustCompile(`S-\d{3,}`)
)

// projectCases is what testfaelle.md of a project says: per requirement the test cases covering it and, where the
// table names them, the existing checks it relies on.
type projectCases struct {
	cases      map[string][]string // S-### → TC-###
	references map[string][]string // S-### → references of the columns positiv, negativ and "schon geprüft durch"
}

func readProjectCases(fsys fs.FS, projects, number string) projectCases {
	pc := projectCases{cases: map[string][]string{}, references: map[string][]string{}}
	dirs, _ := fs.Glob(fsys, path.Join(projects, number+"-*"))
	if len(dirs) == 0 {
		return pc
	}
	raw, err := fs.ReadFile(fsys, path.Join(dirs[0], "testfaelle.md"))
	if err != nil {
		return pc
	}
	current := ""
	for _, line := range strings.Split(string(raw), "\n") {
		if m := tcHeading.FindStringSubmatch(line); m != nil {
			current = m[1]
			continue
		}
		if m := coversLine.FindStringSubmatch(line); m != nil && current != "" {
			for _, s := range requirement.FindAllString(m[1], -1) {
				pc.cases[s] = append(pc.cases[s], current)
			}
		}
		pc.addReference(line)
	}
	return pc
}

// addReference reads a row "| S-### | positiv | negativ | schon geprüft durch |" of the table Abdeckung: the field
// "schon geprüft durch" and a field of positiv or negativ without a TC-### and without "entfällt, …" are references
// to an existing check (template of testfaelle.md), each once.
func (pc projectCases) addReference(line string) {
	cells := strings.Split(strings.Trim(strings.TrimSpace(line), "|"), "|")
	if len(cells) < 4 || !requirement.MatchString(strings.TrimSpace(cells[0])) {
		return
	}
	s := strings.TrimSpace(cells[0])
	for i, cell := range cells[1:4] {
		ref := strings.TrimSpace(cell)
		testColumn := i < 2
		if ref == "" || ref == "—" || ref == "-" || testColumn && (strings.HasPrefix(ref, "entfällt") || testCase.MatchString(ref)) ||
			contains(pc.references[s], ref) {
			continue
		}
		pc.references[s] = append(pc.references[s], ref)
	}
}

// coveragePage: per requirement of the living specification its origins, the test cases that cover them and the
// places of their tests (tests of the umbrella and the tests the overviews of the services list).
func coveragePage(fsys fs.FS, m umbrellaModel, places map[string][]string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Anforderungsabdeckung\n\n%s Je Anforderung der lebenden Spezifikation ihre Herkunft, die Testfälle des Vorhabens, die sie belegen, und die Fundstellen der Tests.\n",
		generatedNote)
	cases := map[string]projectCases{}
	entries, _ := fs.ReadDir(fsys, m.profile.livingSpec)
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") || notRequirements[e.Name()] {
			continue
		}
		raw, _ := fs.ReadFile(fsys, path.Join(m.profile.livingSpec, e.Name()))
		b.WriteString(specFileCoverage(fsys, m.profile.projects, e.Name(), string(raw), cases, places))
	}
	return b.String()
}

func specFileCoverage(fsys fs.FS, projects, file, content string, cases map[string]projectCases, places map[string][]string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "\n## %s\n", strings.TrimSuffix(file, ".md"))
	for _, block := range strings.Split(content, "\n### ")[1:] {
		title, body, _ := strings.Cut(block, "\n")
		fmt.Fprintf(&b, "\n### %s\n\n", strings.TrimSpace(title))
		for _, line := range strings.Split(body, "\n") {
			if rest, ok := strings.CutPrefix(line, "Herkunft:"); ok {
				for _, o := range originRef.FindAllStringSubmatch(rest, -1) {
					if _, read := cases[o[1]]; !read {
						cases[o[1]] = readProjectCases(fsys, projects, o[1])
					}
					b.WriteString(originLine(o[1], "S-"+o[2], cases[o[1]], places) + "\n")
				}
			}
		}
	}
	return b.String()
}

// originLine: "- 001 S-001: TC-001 — `place`, …" for one origin of a requirement.
func originLine(project, s string, pc projectCases, places map[string][]string) string {
	var parts []string
	for _, tc := range pc.cases[s] {
		found := places[project+" "+tc]
		if len(found) == 0 {
			parts = append(parts, tc+" ohne Test")
			continue
		}
		parts = append(parts, tc+" — "+strings.Join(code(found), ", "))
	}
	parts = append(parts, pc.references[s]...)
	if len(parts) == 0 {
		parts = append(parts, "ohne Testfall")
	}
	return fmt.Sprintf("- %s %s: %s", project, s, strings.Join(parts, "; "))
}

// testPlaces are the places of the tests by test reference: the tests of the umbrella itself and the tests the
// overviews of the submodules list.
func testPlaces(fsys fs.FS, m umbrellaModel) map[string][]string {
	skip := []string{}
	for _, s := range m.subs {
		skip = append(skip, s.path)
	}
	places := map[string][]string{}
	for _, t := range findTests(fsys, append(skip, "modules")...) {
		places[t.ref] = append(places[t.ref], t.place)
	}
	for _, mod := range m.modules {
		for _, t := range mod.overview.tests {
			places[t.ref] = append(places[t.ref], t.place)
		}
	}
	return places
}
