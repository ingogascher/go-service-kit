// Package migrations holds the migrations of the auth service: those of the module, and the set of a project's own.
package migrations

import (
	"errors"

	"gorm.io/gorm"

	"github.com/ingogascher/go-service-kit/database"
)

// The bookkeepings of the applied migrations. Those before v0.16.0 (go_service_kit_migrations, schema_migrations) stay
// unread.
const (
	KitTable     = "kit_migrations"
	ProjectTable = "project_migrations"
)

// Kit are the migrations of the module.
func Kit() database.MigrationSet {
	return database.MigrationSet{Table: KitTable, Migrations: []database.Migration{
		{ID: "0001_users_sessions_outbox", Up: func(*gorm.DB) error { return errors.New("not implemented") }},
	}}
}

// Project are the project's own migrations.
func Project(own []database.Migration) database.MigrationSet {
	return database.MigrationSet{Table: ProjectTable, Migrations: own}
}
