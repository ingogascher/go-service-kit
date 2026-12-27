package overview

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
)

// profile is what the umbrella overview reads from the project profile .claude/devtools.md.
type profile struct {
	livingSpec string // empty: none
	adrDir     string
	projects   string
}

func readProfile(fsys fs.FS) profile {
	p := profile{adrDir: "docs/adr", projects: "docs/vorhaben"}
	raw, _ := fs.ReadFile(fsys, ".claude/devtools.md")
	for _, line := range strings.Split(string(raw), "\n") {
		key, value, ok := strings.Cut(strings.TrimPrefix(strings.TrimSpace(line), "- "), ":")
		value = strings.TrimSpace(value)
		if !ok || value == "" || strings.HasPrefix(value, "<") || strings.EqualFold(value, "keine") {
			continue
		}
		switch strings.TrimSpace(key) {
		case "Lebende Spezifikation":
			p.livingSpec = strings.TrimSuffix(value, "/")
		case "ADR-Verzeichnis":
			p.adrDir = strings.TrimSuffix(value, "/")
		case "Vorhaben-Verzeichnis":
			p.projects = strings.TrimSuffix(value, "/")
		}
	}
	return p
}

// submodule is an entry of .gitmodules.
type submodule struct {
	path, url, branch string
}

func readSubmodules(fsys fs.FS) []submodule {
	raw, _ := fs.ReadFile(fsys, ".gitmodules")
	var out []submodule
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "[submodule") {
			out = append(out, submodule{})
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok || len(out) == 0 {
			continue
		}
		s := &out[len(out)-1]
		switch strings.TrimSpace(key) {
		case "path":
			s.path = strings.TrimSpace(value)
		case "url":
			s.url = strings.TrimSpace(value)
		case "branch":
			s.branch = strings.TrimSpace(value)
		}
	}
	origin := originURL(fsys)
	for i := range out {
		out[i].url = resolveRelative(origin, out[i].url)
	}
	return out
}

// originURL is the URL of the remote origin in .git/config of the root; empty if there is none (no repository, a
// worktree whose .git is a file).
func originURL(fsys fs.FS) string {
	raw, err := fs.ReadFile(fsys, ".git/config")
	if err != nil {
		return ""
	}
	inOrigin := false
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "[") {
			inOrigin = line == `[remote "origin"]`
			continue
		}
		if key, value, ok := strings.Cut(line, "="); ok && inOrigin && strings.TrimSpace(key) == "url" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

// resolveRelative resolves a relative submodule URL (./x, ../x) against the origin of the root, as git does; any
// other URL, or a relative one without a web-addressable origin, stays as it is.
func resolveRelative(origin, url string) string {
	if !strings.HasPrefix(url, "./") && !strings.HasPrefix(url, "../") {
		return url
	}
	base := strings.TrimSuffix(origin, ".git")
	if m := sshGitHub.FindStringSubmatch(base); m != nil {
		base = "https://github.com/" + m[1]
	}
	rest, ok := strings.CutPrefix(base, "https://")
	if !ok {
		return url
	}
	host, repoPath, _ := strings.Cut(rest, "/")
	return "https://" + host + path.Join("/", repoPath, url)
}

// requireCheckedOut stops when a submodule is missing or empty: the overview would silently lack its part.
func requireCheckedOut(fsys fs.FS, subs []submodule) error {
	var missing []string
	for _, s := range subs {
		entries, err := fs.ReadDir(fsys, s.path)
		if err != nil || len(entries) == 0 {
			missing = append(missing, s.path)
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("nicht ausgecheckt: %s — erst `git submodule update --init`",
			strings.Join(missing, ", "))
	}
	return nil
}

// sshGitHub is the SSH form of a GitHub URL, scp-like or ssh:// with an optional port; group 1 is owner/repo.
var sshGitHub = regexp.MustCompile(`^(?:git@github\.com:|ssh://git@github\.com(?::\d+)?/)(.+)$`)

// blobURL is the address of a file of the submodule on its main branch (GitHub form); empty if the URL is no web
// address.
func (s submodule) blobURL(file string) string {
	base := strings.TrimSuffix(s.url, ".git")
	if m := sshGitHub.FindStringSubmatch(base); m != nil {
		base = "https://github.com/" + m[1]
	}
	if !strings.HasPrefix(base, "https://") {
		return ""
	}
	branch := s.branch
	if branch == "" {
		branch = "main"
	}
	return base + "/blob/" + branch + "/" + file
}

// composeService is a service of the resolved Compose configuration.
type composeService struct {
	Image string `json:"image"`
	Build *struct {
		Context string `json:"context"`
	} `json:"build"`
	Labels    composeLabels  `json:"labels"`
	Profiles  []string       `json:"profiles"`
	Networks  map[string]any `json:"networks"`
	DependsOn map[string]any `json:"depends_on"`
	Volumes   []struct {
		Type   string `json:"type"`
		Source string `json:"source"`
	} `json:"volumes"`
}

// composeLabels are the labels of a service: a map, or a list of name=value when Compose merged them from several files
// without interpolation.
type composeLabels map[string]string

// UnmarshalJSON reads both forms.
func (l *composeLabels) UnmarshalJSON(raw []byte) error {
	var list []string
	if json.Unmarshal(raw, &list) != nil {
		return json.Unmarshal(raw, (*map[string]string)(l))
	}
	*l = make(composeLabels, len(list))
	for _, entry := range list {
		name, value, _ := strings.Cut(entry, "=")
		(*l)[name] = value
	}
	return nil
}

// layerLabel names the layer of a service in the service map.
const layerLabel = "overview.ebene"

type compose struct {
	Services map[string]composeService `json:"services"`
	Volumes  map[string]any            `json:"volumes"` // the named volumes, declared at the top level
}

// readCompose reads the resolved Compose configuration; build contexts become relative to the root.
func readCompose(file, root string) (compose, error) {
	if file == "" {
		return compose{}, errors.New("das aufgelöste Compose fehlt (docker compose config --format json)")
	}
	raw, err := os.ReadFile(file) //nolint:gosec // G304: the configuration named by the caller (make docs)
	if err != nil {
		return compose{}, err
	}
	var c compose
	if err := json.Unmarshal(raw, &c); err != nil {
		return compose{}, fmt.Errorf("aufgelöstes Compose: %w", err)
	}
	for name, s := range c.Services {
		if s.Build != nil {
			s.Build.Context = inRepository(root, s.Build.Context)
			c.Services[name] = s
		}
	}
	return c, nil
}

// inRepository is a build context as a path relative to the root. Compose resolves contexts on the host, the generator
// may see the repository elsewhere (/repo in a container): then the longest tail of the path that is a directory of
// the repository.
func inRepository(root, context string) string {
	if !filepath.IsAbs(context) {
		return filepath.ToSlash(filepath.Clean(context))
	}
	if rel, err := filepath.Rel(root, context); err == nil && !strings.HasPrefix(rel, "..") {
		return filepath.ToSlash(rel)
	}
	parts := strings.Split(filepath.ToSlash(filepath.Clean(context)), "/")
	for i := 1; i < len(parts); i++ {
		tail := strings.Join(parts[i:], "/")
		if info, err := os.Stat(filepath.Join(root, tail)); err == nil && info.IsDir() {
			return tail
		}
	}
	return filepath.ToSlash(context)
}

// serviceOverview is what the umbrella reads from the generated overview of a submodule — never its code.
type serviceOverview struct {
	exists   bool
	gateway  bool // a gateway overview: routes with target, no slices
	purpose  string
	slices   []string
	database bool
	tests    []testRef
	upstream []string // gateway: the target services of its routes
}

var (
	summaryName = regexp.MustCompile(`^<summary><b>([^<]+)</b>`)
	testLine    = regexp.MustCompile("^- (\\d{3} TC-\\d{3,}) — `([^`]+)`")
)

func readServiceOverview(fsys fs.FS, dir string) serviceOverview {
	raw, err := fs.ReadFile(fsys, path.Join(dir, overviewDir, readmePage))
	if err != nil {
		return serviceOverview{}
	}
	page := string(raw)
	o := serviceOverview{exists: true}
	o.gateway = !strings.Contains(page, "\n## Slices\n")
	for _, line := range strings.Split(page, "\n") {
		if rest, ok := strings.CutPrefix(line, purposePrefix); ok && o.purpose == "" {
			o.purpose = rest
		}
		if m := summaryName.FindStringSubmatch(line); m != nil {
			o.slices = append(o.slices, m[1])
		}
		if m := testLine.FindStringSubmatch(line); m != nil {
			o.tests = append(o.tests, testRef{ref: m[1], place: path.Join(dir, m[2])})
		}
	}
	o.database = !o.gateway && !strings.Contains(markdownSection(page, "Datenbank"), noDatabase)
	if o.gateway {
		o.upstream = gatewayTargets(markdownSection(page, "Wege"))
	}
	return o
}

// gatewayTargets are the distinct targets (third column) of the route table of a gateway overview, in order.
func gatewayTargets(routes string) []string {
	var out []string
	for _, line := range strings.Split(routes, "\n") {
		cells := strings.Split(strings.Trim(strings.TrimSpace(line), "|"), "|")
		if len(cells) < 4 || !strings.HasPrefix(strings.TrimSpace(line), "|") {
			continue
		}
		target := strings.TrimSpace(cells[2])
		if target == "Ziel" || strings.HasPrefix(target, "---") || contains(out, target) {
			continue
		}
		out = append(out, target)
	}
	return out
}

// markdownSection is the text below the heading "## title" up to the next heading of the same or a higher level.
func markdownSection(page, title string) string {
	var out []string
	in := false
	for _, line := range strings.Split(page, "\n") {
		if strings.HasPrefix(line, "# ") || strings.HasPrefix(line, "## ") {
			if in {
				break
			}
			in = strings.TrimSpace(strings.TrimLeft(line, "#")) == title
			continue
		}
		if in {
			out = append(out, line)
		}
	}
	return strings.Join(out, "\n")
}
