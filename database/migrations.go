package database

import (
	"context"

	"gorm.io/gorm"
)

// Migration is one change of the schema, written with the ORM. An applied one never changes; a change is a new one.
type Migration struct {
	// ID names the migration in the bookkeeping, e.g. "0001_users"; it never changes.
	ID string
	// Up applies the change in the transaction tx.
	Up func(tx *gorm.DB) error
}

// MigrationSet are migrations in the order they are applied, with a bookkeeping of their own.
type MigrationSet struct {
	// Table is the bookkeeping of the set.
	Table      string
	Migrations []Migration
}

// Migrate applies the migrations of the sets, in their order, that are not booked yet, each in its own transaction with
// its booking. The first that fails ends the run: nothing of it stays, and the error names its ID.
func Migrate(_ context.Context, _ *gorm.DB, _ ...MigrationSet) error {
	return errNotImplemented
}
