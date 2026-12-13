package overview

import (
	"bufio"
	"bytes"
	"fmt"
	"html/template"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// The rows of the coverage report for code outside the slices.
const (
	coverageShared = "gemeinsam"
	coverageBlocks = "Go-Bausteine"
)

// CoverageReport writes index.html (coverage per slice, each row linking the line report <name>.html of its profile)
// and slices.tsv into dir, from the Go text coverage profiles <name>.out in dir.
func CoverageReport(dir string) error {
	profiles, err := filepath.Glob(filepath.Join(dir, "*.out"))
	if err != nil {
		return err
	}
	sort.Strings(profiles)
	rows := map[string]*coverageRow{}
	for _, p := range profiles {
		if err := addProfile(rows, p); err != nil {
			return err
		}
	}
	ordered := orderRows(rows)
	var tsv strings.Builder
	for _, r := range ordered {
		fmt.Fprintf(&tsv, "%s\t%s\n", r.Name, r.Percent())
	}
	if err := writeFile(filepath.Join(dir, "slices.tsv"), tsv.String()); err != nil {
		return err
	}
	var page bytes.Buffer
	if err := coverageIndex.Execute(&page, ordered); err != nil {
		return err
	}
	return writeFile(filepath.Join(dir, "index.html"), page.String())
}

// coverageRow is the coverage of a slice, of the shared code or of the Go building blocks.
type coverageRow struct {
	Name       string
	LineReport string // the line report of the profile the row comes from
	statements int
	covered    int
}

// Percent is the share of covered statements with one decimal.
func (r coverageRow) Percent() string {
	if r.statements == 0 {
		return "0.0"
	}
	return strconv.FormatFloat(100*float64(r.covered)/float64(r.statements), 'f', 1, 64)
}

// addProfile adds the blocks of a text coverage profile; a block counted in several lines counts once.
func addProfile(rows map[string]*coverageRow, profile string) error {
	f, err := os.Open(profile) //nolint:gosec // G304: a profile in the report directory
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	report := strings.TrimSuffix(filepath.Base(profile), ".out") + ".html"
	type block struct{ statements, count int }
	blocks := map[string]block{}
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) != 3 || strings.HasPrefix(fields[0], "mode:") {
			continue
		}
		statements, _ := strconv.Atoi(fields[1])
		count, _ := strconv.Atoi(fields[2])
		b := blocks[fields[0]]
		blocks[fields[0]] = block{statements: statements, count: max(b.count, count)}
	}
	for key, b := range blocks {
		file, _, _ := strings.Cut(key, ":")
		name := coverageName(file)
		row := rows[name]
		if row == nil {
			row = &coverageRow{Name: name, LineReport: report}
			rows[name] = row
		}
		row.statements += b.statements
		if b.count > 0 {
			row.covered += b.statements
		}
	}
	return scanner.Err()
}

// coverageName is the row a file of a profile counts for.
func coverageName(file string) string {
	if strings.HasPrefix(file, "bausteine/") || strings.HasPrefix(file, ModulePath+"/") {
		return coverageBlocks
	}
	if _, rest, ok := strings.Cut(file, "/internal/features/"); ok {
		slice, _, _ := strings.Cut(rest, "/")
		return slice
	}
	return coverageShared
}

// orderRows: the slices by name, then the shared code, then the Go building blocks.
func orderRows(rows map[string]*coverageRow) []coverageRow {
	var out []coverageRow
	for _, name := range sortedKeys(rows) {
		if name != coverageShared && name != coverageBlocks {
			out = append(out, *rows[name])
		}
	}
	for _, name := range []string{coverageShared, coverageBlocks} {
		if r := rows[name]; r != nil {
			out = append(out, *r)
		}
	}
	return out
}

var coverageIndex = template.Must(template.New("index").Parse(`<!DOCTYPE html>
<html lang="de">
<head><meta charset="utf-8"><title>Abdeckung je Slice</title>
<style>body{font-family:sans-serif;margin:2em}table{border-collapse:collapse}td,th{border:1px solid #ccc;padding:.3em .8em}td.p{text-align:right}</style>
</head>
<body>
<h1>Abdeckung je Slice</h1>
<p>Aus den Testläufen von <code>make tests</code>; jede Zeile führt zum Bericht auf Zeilenebene.</p>
<table>
<tr><th>Teil</th><th>Abdeckung</th></tr>
{{range .}}<tr><td><a href="{{.LineReport}}">{{.Name}}</a></td><td class="p">{{.Percent}} %</td></tr>
{{end}}</table>
</body>
</html>
`))
