package overview_test

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/ingogascher/go-service-kit/overview"
)

// TC-029 — the start page of the coverage report names the coverage per slice and leads to the line report (S-046,
// S-047).
func TestCoverageStartPagePerSlice(t *testing.T) {
	// given: raw coverage data of the service (slices a and b, app and shared) and of the Go building blocks
	dir := t.TempDir()
	write(t, dir, "service.out", "mode: set\n"+
		"shop/internal/features/a/a.go:1.1,2.2 3 1\n"+
		"shop/internal/features/a/a.go:3.1,4.2 1 0\n"+
		"shop/internal/features/b/b.go:1.1,2.2 1 1\n"+
		"shop/internal/features/b/b.go:3.1,4.2 1 0\n"+
		"shop/internal/app/app.go:1.1,2.2 1 1\n"+
		"shop/internal/app/app.go:3.1,4.2 1 0\n"+
		"shop/internal/shared/db/db.go:1.1,2.2 1 1\n"+
		"shop/internal/shared/db/db.go:3.1,4.2 2 0\n")
	write(t, dir, "bausteine.out", "mode: set\n"+
		"bausteine/tokencheck/tokencheck.go:1.1,2.2 9 1\n"+
		"bausteine/tokencheck/tokencheck.go:3.1,4.2 1 0\n")

	// when
	err := overview.CoverageReport(dir)

	// then
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"a": "75.0", "b": "50.0", "gemeinsam": "40.0", "Go-Bausteine": "90.0"}
	if got := slicesTSV(t, dir); !reflect.DeepEqual(got, want) {
		t.Errorf("slices.tsv %v, want %v", got, want)
	}
	index := read(t, dir, "index.html")
	lineReport := map[string]string{"a": "service.html", "b": "service.html", "gemeinsam": "service.html", "Go-Bausteine": "bausteine.html"}
	for name, percent := range want {
		row := tableRow(index, name)
		if !strings.Contains(row, percent) || !strings.Contains(row, `href="`+lineReport[name]) {
			t.Errorf("row %s without %s %% and link to %s: %q", name, percent, lineReport[name], row)
		}
	}
}

// slicesTSV reads slices.tsv: name → percent.
func slicesTSV(t *testing.T, dir string) map[string]string {
	t.Helper()
	got := map[string]string{}
	raw, err := os.ReadFile(filepath.Join(dir, "slices.tsv")) //nolint:gosec // G304: the test's report directory
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		name, percent, _ := strings.Cut(line, "\t")
		got[name] = percent
	}
	return got
}

// tableRow is the HTML table row (<tr>) whose cell text is name.
func tableRow(html, name string) string {
	for _, chunk := range strings.Split(html, "<tr")[1:] {
		row, _, _ := strings.Cut(chunk, "</tr>")
		if strings.Contains(row, ">"+name+"<") {
			return row
		}
	}
	return ""
}
