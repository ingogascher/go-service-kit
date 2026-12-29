package scripts_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// thingRepository is a repository with its table class; the cases of 050 TC-001 add a line to it or use its class.
const thingRepository = `package %s

import "gorm.io/gorm"

type thingRow struct {
	ID   string ` + "`gorm:\"primaryKey\"`" + `
	Name string
}

func things(db *gorm.DB) ([]thingRow, error) {
	var rows []thingRow
	return rows, db.Where(map[string]any{"name": "a"}).Find(&rows).Error
}
`

// databaseRuleCase is a case of 050 TC-001: a Go file with a line, and whether the check refuses that line.
type databaseRuleCase struct {
	name    string
	file    string // name of the file
	line    string // the line of the case
	code    string // the file, %s where the line stands
	refused bool
}

// databaseRuleCases are the cases of 050 TC-001. The exception is written in parts, so this file holds none itself.
func databaseRuleCases() []databaseRuleCase {
	const (
		query   = "package x\n\nimport \"gorm.io/gorm\"\n\nfunc names(db *gorm.DB) ([]string, error) {\n\tvar names []string\n\treturn names, %s\n}\n"
		imports = "package x\n\nimport (\n\t%s\n)\n"
		columns = "package x\n\nimport (\n\t\"gorm.io/gorm\"\n\t\"gorm.io/gorm/clause\"\n)\n\nfunc sorted(db *gorm.DB) *gorm.DB {\n\treturn %s\n}\n"
		allow   = " // policy: " + "allow"
	)
	raw := `db.Raw("SELECT name FROM things").Scan(&names).Error`
	builder := `db.Table("things").Pluck("name", &names).Error`
	return []databaseRuleCase{
		{"SQL as text in a query", "name_repository.go", raw, query, true},
		{"condition as text", "name_repository.go", `db.Table("things").Where("name <> ?", "a").Pluck("name", &names).Error`, query, true},
		{"import of the driver", "name_repository.go", `_ "github.com/jackc/pgx/v5"`, imports, true},
		{"part of the ORM for one database", "name_repository.go", `_ "gorm.io/driver/postgres"`, imports, true},
		{"query outside a repository", "names.go", builder, query, true},
		{"table class outside a repository", "names.go", "var latest thingRow", "package x\n\n%s\n\nfunc latestName() string { return latest.Name }\n", true},
		{"query of the ORM in a repository", "name_repository.go", builder, query, false},
		{"query of the ORM in a migration", "migrations/names.go", builder, query, false},
		{"query of the ORM in a test", "names_test.go", builder, query, false},
		{"exception with a reason", "name_repository.go", raw + allow + " — reads the catalog of the test", query, false},
		{"exception without a reason", "name_repository.go", raw + allow, query, true},
		{"SQL as text in a test", "names_test.go", raw, query, true},
		{"composed text in an order", "name_repository.go", `db.Table("things").Order(names[0] + " desc").Pluck("name", &names).Error`, query, true},
		{"column as raw text", "name_repository.go", `db.Order(clause.OrderByColumn{Column: clause.Column{Name: "lower(name)", Raw: true}})`, columns, true},
	}
}

// 050 TC-001 — the gate refuses what binds the code to one database or bypasses the repositories, naming file and line
// (S-001, S-004, S-005).
func TestTC050_001_DatabaseOnlyThroughTheORMInRepositories(t *testing.T) {
	// given: the working tree of the module with a package per case: a repository and the file of the case
	dir := worktreeCopy(t)
	cases := databaseRuleCases()
	place := func(i int) string { return fmt.Sprintf("auth/internal/features/rulecase%d", i) }
	for i, tc := range cases {
		files := map[string]string{"thing_repository.go": fmt.Sprintf(thingRepository, "x"), tc.file: fmt.Sprintf(tc.code, tc.line)}
		for name, content := range files {
			path := filepath.Join(dir, place(i), name)
			if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}

	// when: the gate step policy runs
	cmd := exec.Command("sh", policyScript) //nolint:gosec // G204: the script of the repository
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()

	// then
	if err == nil {
		t.Errorf("green, want red:\n%s", out)
	}
	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			before, _, _ := strings.Cut(tc.code, "%s")
			at := fmt.Sprintf("%s/%s:%d:", place(i), tc.file, strings.Count(before, "\n")+1)
			if tc.refused && !strings.Contains(string(out), at) {
				t.Errorf("not refused at %s:\n%s", at, out)
			}
			if !tc.refused && strings.Contains(string(out), place(i)+"/") {
				t.Errorf("refused:\n%s", out)
			}
		})
	}
}
