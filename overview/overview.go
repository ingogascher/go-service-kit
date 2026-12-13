// Package overview generates and checks the overview of a repository under docs/overview/: what a Go service, the
// gateway or the umbrella of a project consists of, what it does and how its parts hang together, as Markdown with
// Mermaid diagrams. It reads code, contracts, migrations, Compose configuration and the project profile; it never
// reads Git tags.
package overview

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// Kind is the kind of repository an overview is made for.
type Kind string

// The kinds of repository.
const (
	Service  Kind = "service"
	Gateway  Kind = "gateway"
	Umbrella Kind = "umbrella"
)

// The files of an overview.
const (
	overviewDir    = "docs/overview"
	readmePage     = "README.md"
	dataModelFile  = "datenmodell.md"
	serviceMapFile = "service-map.md"
	dataFlowsFile  = "datenfluesse.md"
)

// Sources are the inputs of a run besides the files of the repository.
type Sources struct {
	// Compose is the resolved Compose configuration of an umbrella: the output of
	// `docker compose config --format json --profile '*'` without the dev overlay.
	Compose string
	// Schema is the database schema of a service as tbls JSON (`tbls out -t json` against the throwaway database
	// after all migrations); read only by Generate.
	Schema string
}

// Generate writes the overview of the repository at root under docs/overview/ (an umbrella also the coverage page of
// the requirements next to its living specification).
func Generate(root string, kind Kind, src Sources) error {
	pages, err := build(root, kind, src, true)
	if err != nil {
		return err
	}
	stale, _ := extraFiles(root, pages)
	for _, file := range stale {
		if err := os.Remove(filepath.Join(root, file)); err != nil {
			return err
		}
	}
	for _, file := range sortedKeys(pages) {
		if err := writeFile(filepath.Join(root, file), pages[file]); err != nil {
			return err
		}
	}
	return nil
}

// Check compares the checked-in overview with what Generate would write now, without changing the working tree and
// without a database (the data model by the checksum of the migrations). err names the stale file and `make docs`;
// hint is not empty when nothing is checked in yet.
func Check(root string, kind Kind, src Sources) (hint string, err error) {
	pages, err := build(root, kind, src, false)
	if err != nil {
		return "", err
	}
	if !checkedIn(root) {
		return "Übersicht: unter " + overviewDir + "/ ist noch nichts eingecheckt — erzeugen mit `make docs`", nil
	}
	var stale []string
	for _, file := range sortedKeys(pages) {
		if reason := staleness(root, file, pages[file]); reason != "" {
			stale = append(stale, file+" "+reason)
		}
	}
	extra, _ := extraFiles(root, pages)
	for _, file := range extra {
		stale = append(stale, file+" wird nicht mehr erzeugt")
	}
	if len(stale) > 0 {
		return "", fmt.Errorf("übersicht veraltet:\n  %s\nneu erzeugen mit `make docs`", strings.Join(stale, "\n  "))
	}
	return "", nil
}

// build is every page of the overview by path relative to the root. Without generating, the data model page holds
// only its checksum line: the check compares nothing else of it.
func build(root string, kind Kind, src Sources, generating bool) (map[string]string, error) {
	fsys := os.DirFS(root)
	var pages map[string]string
	switch kind {
	case Service:
		s, err := readService(fsys, root)
		if err != nil {
			return nil, err
		}
		model, err := dataModel(s.source, s, src, generating)
		if err != nil {
			return nil, err
		}
		pages = servicePages(s, model)
	case Gateway:
		pages = gatewayPages(fsys)
	case Umbrella:
		m, err := readUmbrella(fsys, root, src)
		if err != nil {
			return nil, err
		}
		pages = umbrellaPages(fsys, m)
	default:
		return nil, fmt.Errorf("unbekannte Art %q (service, gateway, umbrella)", kind)
	}
	out := map[string]string{}
	for file, content := range pages {
		if !strings.Contains(file, "/") {
			file = overviewDir + "/" + file
		}
		out[file] = content
	}
	return out, nil
}

func dataModel(fsys fs.FS, s serviceModel, src Sources, generating bool) (string, error) {
	if !s.migrations.exist() {
		return "", nil
	}
	sum, err := s.migrations.checksum(fsys)
	if err != nil {
		return "", err
	}
	if !generating {
		return checksumMarker(sum), nil
	}
	if src.Schema == "" {
		return "", errors.New("datenmodell: das Schema der Datenbank fehlt (tbls gegen die Wegwerf-Datenbank, make docs)")
	}
	d, err := erDiagram(src.Schema)
	if err != nil {
		return "", err
	}
	return dataModelPage(s.name, s.migrations, sum, d), nil
}

func checksumMarker(sum string) string {
	return "<!-- Prüfsumme der Migrationen: " + sum + " -->"
}

func umbrellaPages(fsys fs.FS, m umbrellaModel) map[string]string {
	pages := map[string]string{
		readmePage:     entryPage(fsys, m),
		serviceMapFile: serviceMapPage(m),
		dataFlowsFile:  dataFlowsPage(m),
	}
	if m.profile.livingSpec != "" {
		pages[path.Join(m.profile.livingSpec, coverageFile)] = coveragePage(fsys, m, testPlaces(fsys, m))
	}
	return pages
}

// staleness is why the checked-in file differs from what would be generated; empty if it does not.
func staleness(root, file, want string) string {
	raw, err := os.ReadFile(filepath.Join(root, file)) //nolint:gosec // G304: a file of the overview
	if err != nil {
		return "fehlt"
	}
	if path.Base(file) == dataModelFile {
		if m := checksumLine.FindStringSubmatch(string(raw)); m == nil || checksumMarker(m[1]) != want {
			return "ist veraltet: die Migrationen haben sich geändert"
		}
		return ""
	}
	if !bytes.Equal(raw, []byte(want)) {
		return "ist veraltet"
	}
	return ""
}

// checkedIn: something lies under docs/overview/.
func checkedIn(root string) bool {
	entries, err := os.ReadDir(filepath.Join(root, overviewDir))
	return err == nil && len(entries) > 0
}

// extraFiles are the files under docs/overview/ that the overview does not consist of (any more).
func extraFiles(root string, pages map[string]string) ([]string, error) {
	entries, err := os.ReadDir(filepath.Join(root, overviewDir))
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range entries {
		file := overviewDir + "/" + e.Name()
		if _, ok := pages[file]; !ok && !e.IsDir() {
			out = append(out, file)
		}
	}
	return out, nil
}

func writeFile(file, content string) error {
	if raw, err := os.ReadFile(file); err == nil && string(raw) == content { //nolint:gosec // G304: a file of the overview
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil { //nolint:gosec // G301: docs readable like the repo
		return err
	}
	return os.WriteFile(file, []byte(content), 0o644) //nolint:gosec // G306: docs readable like the repo
}
