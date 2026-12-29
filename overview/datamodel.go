package overview

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/ingogascher/go-service-kit/messaging"
	"github.com/ingogascher/go-service-kit/overview/mermaid"
)

// bookkeeping are the tables in which the applied migrations are recorded, those of the module before v0.16.0 included;
// not part of the data model.
var bookkeeping = []string{"schema_migrations", "go_service_kit_migrations", "kit_migrations", "project_migrations"}

// checksumLine marks the checksum of the migrations in the data model page; the check compares it without database.
var checksumLine = regexp.MustCompile(`<!-- Prüfsumme der Migrationen: ([0-9a-f]+) -->`)

// migrations are the migrations of a service: the .sql and .go files of the directories named migrations under internal/.
type migrations struct {
	dir   string // the first such directory, relative to the root
	files []string
}

func findMigrations(fsys fs.FS) migrations {
	var m migrations
	_ = fs.WalkDir(fsys, "internal", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			if err == nil && d.Name() == "testdata" {
				return fs.SkipDir
			}
			return nil
		}
		if path.Base(path.Dir(p)) == "migrations" && isMigration(p) {
			if m.dir == "" {
				m.dir = path.Dir(p)
			}
			m.files = append(m.files, p)
		}
		return nil
	})
	sort.Strings(m.files)
	return m
}

// isMigration: the file holds a migration, in SQL or in Go.
func isMigration(file string) bool {
	return strings.HasSuffix(file, ".sql") || strings.HasSuffix(file, ".go") && !strings.HasSuffix(file, "_test.go")
}

func (m migrations) exist() bool { return len(m.files) > 0 }

// checksum is the SHA-256 over name and content of every migration.
func (m migrations) checksum(fsys fs.FS) (string, error) {
	h := sha256.New()
	for _, f := range m.files {
		raw, err := fs.ReadFile(fsys, f)
		if err != nil {
			return "", err
		}
		_, _ = fmt.Fprintf(h, "%s\x00%d\x00", f, len(raw)) // a hash never fails to write
		h.Write(raw)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// createsTable are the places in a migration that name a table: CREATE TABLE in SQL, the table class in Go.
var createsTable = []*regexp.Regexp{
	regexp.MustCompile(`(?i)CREATE\s+TABLE\s+(?:IF\s+NOT\s+EXISTS\s+)?(?:\w+\.)?"?(\w+)"?`),
	regexp.MustCompile(`TableName\(\)\s*string\s*\{\s*return\s+"(\w+)"`),
}

// tables are the names of the tables the migrations create, sorted.
func (m migrations) tables(fsys fs.FS) []string {
	seen := map[string]bool{}
	for _, f := range m.files {
		raw, _ := fs.ReadFile(fsys, f)
		for _, names := range createsTable {
			for _, match := range names.FindAllStringSubmatch(string(raw), -1) {
				seen[match[1]] = true
			}
		}
		if strings.Contains(string(raw), "messaging.CreateOutboxTable(") {
			seen[messaging.OutboxTable] = true
		}
	}
	return sortedKeys(seen)
}

// tblsSchema is the part of the tbls JSON schema the data model reads.
type tblsSchema struct {
	Tables []struct {
		Name    string `json:"name"`
		Columns []struct {
			Name string `json:"name"`
			Type string `json:"type"`
		} `json:"columns"`
		Constraints []struct {
			Type    string   `json:"type"`
			Columns []string `json:"columns"`
		} `json:"constraints"`
	} `json:"tables"`
	Relations []struct {
		Table       string   `json:"table"`
		Columns     []string `json:"columns"`
		ParentTable string   `json:"parent_table"`
	} `json:"relations"`
}

// erDiagram reads the tbls schema of the database after all migrations as an ER diagram, without the migration
// bookkeeping.
func erDiagram(schemaFile string) (mermaid.ERDiagram, error) {
	raw, err := os.ReadFile(schemaFile) //nolint:gosec // G304: the schema file named by the caller (make docs)
	if err != nil {
		return mermaid.ERDiagram{}, fmt.Errorf("datenmodell: Schema der Datenbank: %w", err)
	}
	var s tblsSchema
	if err := json.Unmarshal(raw, &s); err != nil {
		return mermaid.ERDiagram{}, fmt.Errorf("datenmodell: Schema der Datenbank: %w", err)
	}
	var d mermaid.ERDiagram
	for _, t := range s.Tables {
		name := tableName(t.Name)
		if slices.Contains(bookkeeping, name) {
			continue
		}
		keys := map[string][]string{}
		for _, c := range t.Constraints {
			for _, col := range c.Columns {
				if k := keyOf(c.Type); k != "" {
					keys[col] = append(keys[col], k)
				}
			}
		}
		table := mermaid.Table{Name: name}
		for _, c := range t.Columns {
			table.Columns = append(table.Columns, mermaid.Column{Name: c.Name, Type: c.Type, Key: strings.Join(keys[c.Name], ", ")})
		}
		d.Tables = append(d.Tables, table)
	}
	for _, r := range s.Relations {
		d.Relations = append(d.Relations, mermaid.Relation{From: tableName(r.Table), To: tableName(r.ParentTable),
			Label: strings.Join(r.Columns, ", ")})
	}
	return d, nil
}

func tableName(qualified string) string {
	return strings.TrimPrefix(qualified, "public.")
}

func keyOf(constraint string) string {
	switch constraint {
	case "PRIMARY KEY":
		return "PK"
	case "FOREIGN KEY":
		return "FK"
	case "UNIQUE":
		return "UK"
	}
	return ""
}

// dataModelPage is the page of the data model: the checksum of the migrations, then the ER diagram.
func dataModelPage(name string, m migrations, checksum string, d mermaid.ERDiagram) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Datenmodell: %s\n\n<!-- Prüfsumme der Migrationen: %s -->\n\n", name, checksum)
	fmt.Fprintf(&b, "%s\n\nStand nach allen Migrationen unter `%s/`, gelesen aus einer frischen Datenbank. %s\n\n",
		generatedNote, m.dir, "Ändert sich eine Migration, ist die Seite veraltet, bis `make docs` sie neu erzeugt.")
	b.WriteString(d.Block() + "\n\n[Zurück zur Übersicht](README.md)\n")
	return b.String()
}
