package overview

import (
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"sort"
	"strings"
)

// testRef is a test with a test reference: "NNN TC-###" in its name, in the comment above it or in a string or comment
// of its body (a subtest name, a field of a table), or a name containing tc_NNN_###.
type testRef struct {
	ref   string // "010 TC-003"
	place string // file:line of the test, relative to the root
}

var (
	refInComment = regexp.MustCompile(`\b(\d{3}) TC-(\d{3,})\b`)
	refInName    = regexp.MustCompile(`(?:^|_)tc_(\d{3})_(\d{3,})(?:_|$)`)
	goTest       = regexp.MustCompile(`^func (Test\w*)\(`)
	shellTest    = regexp.MustCompile(`^\s*(?:function\s+)?((?:tc|test)_\w+)\s*\(\)`)
	pythonTest   = regexp.MustCompile(`^\s*(?:async\s+)?def (test_\w+)\(`)
)

// skippedDirs are never searched for tests: copies of the Go building block, fixtures, generated and foreign code.
var skippedDirs = map[string]bool{
	".git": true, "bausteine": true, "testdata": true, "node_modules": true, "vendor": true, ".cover": true,
	"docs": true, ".venv": true,
}

// findTests lists the tests with a test reference below the root, by reference and place. A directory in skip
// (relative to the root) and every nested repository (a directory with .git) are left out.
func findTests(fsys fs.FS, skip ...string) []testRef {
	var out []testRef
	_ = fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil && d != nil && d.IsDir() {
			return fs.SkipDir // an unreadable directory (e.g. data of a container) holds no tests of the repository
		}
		if err != nil {
			return err
		}
		if d.IsDir() {
			if p != "." && (skippedDirs[d.Name()] || contains(skip, p) || isRepository(fsys, p)) {
				return fs.SkipDir
			}
			return nil
		}
		if pattern := testPattern(p); pattern != nil {
			out = append(out, testsInFile(fsys, p, pattern)...)
		}
		return nil
	})
	sort.Slice(out, func(i, j int) bool {
		if out[i].ref != out[j].ref {
			return out[i].ref < out[j].ref
		}
		return out[i].place < out[j].place
	})
	return out
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func isRepository(fsys fs.FS, dir string) bool {
	_, err := fs.Stat(fsys, path.Join(dir, ".git"))
	return err == nil
}

// testPattern is how a test is declared in the file, nil if the file holds no tests.
func testPattern(p string) *regexp.Regexp {
	base := path.Base(p)
	switch {
	case strings.HasSuffix(base, "_test.go"):
		return goTest
	case strings.HasSuffix(base, ".sh"), strings.HasSuffix(base, ".bash"):
		return shellTest
	case strings.HasSuffix(base, ".py") && (strings.HasPrefix(base, "test_") || strings.HasSuffix(base, "_test.py")):
		return pythonTest
	}
	return nil
}

// testsInFile are the tests of a file with their test references: from the name, the comment lines right above and
// the body.
func testsInFile(fsys fs.FS, p string, pattern *regexp.Regexp) []testRef {
	raw, err := fs.ReadFile(fsys, p)
	if err != nil {
		return nil
	}
	lines := strings.Split(string(raw), "\n")
	var out []testRef
	for i, line := range lines {
		m := pattern.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		place := fmt.Sprintf("%s:%d", p, i+1)
		for _, ref := range testReferences(m[1], commentAbove(lines, i)+"\n"+body(lines, i, pattern != pythonTest)) {
			out = append(out, testRef{ref: ref, place: place})
		}
	}
	return out
}

// commentAbove is the block of comment lines (// or #) right above line i.
func commentAbove(lines []string, i int) string {
	var block []string
	for j := i - 1; j >= 0; j-- {
		t := strings.TrimSpace(lines[j])
		if !strings.HasPrefix(t, "//") && !strings.HasPrefix(t, "#") {
			break
		}
		block = append(block, t)
	}
	return strings.Join(block, "\n")
}

// body is the test declared on line i: the declaration line and the lines of its body. In Go and shell the body ends
// at the first line that starts with } and is not indented deeper than the declaration (a raw string or a heredoc
// may have lines in column 0); a declaration that does not end with { is a one-liner without a body below. In Python
// the body is the lines indented deeper than the declaration.
func body(lines []string, i int, braces bool) string {
	if braces && !strings.HasSuffix(strings.TrimSpace(lines[i]), "{") {
		return lines[i]
	}
	depth := indentation(lines[i])
	block := []string{lines[i]}
	for _, line := range lines[i+1:] {
		trimmed := strings.TrimSpace(line)
		closing := strings.HasPrefix(trimmed, "}")
		if !braces {
			closing = trimmed != ""
		}
		if closing && indentation(line) <= depth {
			break
		}
		block = append(block, line)
	}
	return strings.Join(block, "\n")
}

// indentation is the length of the leading blanks and tabs of a line.
func indentation(line string) int {
	return len(line) - len(strings.TrimLeft(line, " \t"))
}

// testReferences are the distinct references of a test from its name and the text around it (comment, body).
func testReferences(name, text string) []string {
	seen := map[string]bool{}
	var out []string
	add := func(project, tc string) {
		ref := project + " TC-" + tc
		if !seen[ref] {
			seen[ref] = true
			out = append(out, ref)
		}
	}
	if m := refInName.FindStringSubmatch(name); m != nil {
		add(m[1], m[2])
	}
	for _, m := range refInComment.FindAllStringSubmatch(name+"\n"+text, -1) {
		add(m[1], m[2])
	}
	return out
}
