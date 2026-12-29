package overview_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/ingogascher/go-service-kit/auth"
	"github.com/ingogascher/go-service-kit/database"
)

// profile is the table of the project in the test; it belongs to a user of the module.
type profile struct {
	ID        int64     `gorm:"primaryKey;autoIncrement"`
	UserID    string    `gorm:"not null"`
	User      *userRef  `gorm:"foreignKey:UserID"`
	Nickname  string    `gorm:"not null;uniqueIndex"`
	CreatedAt time.Time `gorm:"not null"`
}

func (profile) TableName() string { return "profiles" }

type userRef struct {
	ID string `gorm:"primaryKey"`
}

func (userRef) TableName() string { return "users" }

// 050 TC-009 (ersetzt den Teil zum Datenmodell aus 012 TC-037) — the overview of an auth service shows its data model
// after all migrations of module and project, with general type names (S-012).
func TestTC050_009_DataModelOfModuleAndProject(t *testing.T) {
	// given: an auth service with the migrations of the module and one of the project
	root := fixture(t, authsvcFixture)
	withModuleSource(t, root)
	own := []database.Migration{{ID: "0001_profiles", Up: func(tx *gorm.DB) error { return tx.Migrator().CreateTable(&profile{}) }}}

	// when: the overview is generated, the schema from the migrations
	schema := filepath.Join(t.TempDir(), "schema.json")
	out, err := os.Create(schema) //nolint:gosec // G304: inside the test's temporary tree
	if err != nil {
		t.Fatal(err)
	}
	if err := auth.WriteSchema(t.Context(), out, own); err != nil {
		t.Fatalf("schema: %v", err)
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
	generateWith(t, root, schema)

	// then
	model := charts(read(t, root, dataModel))[0].text
	for _, want := range [][]string{
		{"users {"}, {"Text", "id", "PK"}, {"Text", "name"}, {"Boolean", "active"}, {"Text", "password_hash"},
		{"Boolean", "must_change_password"}, {"DateTime", "updated_at"},
		{"sessions {"}, {"Text", "user_id", "FK"}, {"DateTime", "ended_at"},
		{"event_outbox {"}, {"Integer", "position", "PK"}, {"DateTime", "occurred_at"}, {"Text", "body"}, {"Text", "trace"},
		{"profiles {"}, {"Integer", "id", "PK"}, {"Text", "nickname", "UK"},
		{"sessions }o--|| users", "user_id"}, {"profiles }o--|| users", "user_id"},
	} {
		if len(linesWith(model, want...)) == 0 {
			t.Errorf("data model without %q:\n%s", want, model)
		}
	}
	for _, table := range []string{"go_service_kit_migrations", "schema_migrations", "kit_migrations", "project_migrations"} {
		if containsWord(model, table) {
			t.Errorf("data model with the bookkeeping %s:\n%s", table, model)
		}
	}
	if slices := charts(section(read(t, root, readme), "Slices")); !hasEdge(slices, "usermanagement", "Datenbank", "") {
		t.Errorf("diagram of the slices without the database: %q", namedEdges(slices))
	}
}
