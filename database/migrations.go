package database

import (
	"context"
	"fmt"
	"slices"
	"time"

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

// booking is a row of a bookkeeping: a migration that is applied.
type booking struct {
	ID        string    `gorm:"primaryKey"`
	AppliedAt time.Time `gorm:"not null"`
}

// Migrate applies the migrations of the sets, in their order, that are not booked yet, each in its own transaction with
// its booking and without a limit for its queries. The first that fails ends the run: nothing of it stays, and the error
// names its ID.
func Migrate(ctx context.Context, db *gorm.DB, sets ...MigrationSet) error {
	for _, set := range sets {
		if err := apply(db.WithContext(ctx), set); err != nil {
			return err
		}
	}
	return nil
}

func apply(db *gorm.DB, set MigrationSet) error {
	if !db.Migrator().HasTable(set.Table) {
		if err := db.Table(set.Table).Migrator().CreateTable(&booking{}); err != nil {
			return fmt.Errorf("migrations: bookkeeping %s: %w", set.Table, err)
		}
	}
	var applied []string
	if err := db.Table(set.Table).Pluck("id", &applied).Error; err != nil {
		return fmt.Errorf("migrations: bookkeeping %s: %w", set.Table, err)
	}
	for _, m := range set.Migrations {
		if slices.Contains(applied, m.ID) {
			continue
		}
		err := db.Transaction(func(tx *gorm.DB) error {
			if err := withoutLimit(tx); err != nil {
				return err
			}
			if err := m.Up(tx); err != nil {
				return err
			}
			return tx.Table(set.Table).Create(&booking{ID: m.ID, AppliedAt: time.Now().UTC()}).Error
		})
		if err != nil {
			return fmt.Errorf("migration %s: %w", m.ID, err)
		}
	}
	return nil
}

// withoutLimit lifts the limit for the queries of the transaction tx (package postgres): a change of a large table may
// take minutes. SQLite has no limit.
func withoutLimit(tx *gorm.DB) error {
	if tx.Name() != "postgres" {
		return nil
	}
	return tx.Exec("SET LOCAL statement_timeout = 0").Error // policy: allow — das ORM kennt die Grenze nicht
}
