package integration

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/ingogascher/go-service-kit/database"
	"github.com/ingogascher/go-service-kit/database/databasetest"
	"github.com/ingogascher/go-service-kit/messaging"

	"github.com/ingogascher/go-service-kit/auth/internal/shared/migrations"
)

// note is a table the migrations of the test create.
type note struct {
	ID   string `gorm:"primaryKey"`
	Text string `gorm:"not null"`
}

// creates is a migration that creates the table and then ends with the error (nil: succeeds).
func creates(id, table string, err error) database.Migration {
	return database.Migration{ID: id, Up: func(tx *gorm.DB) error {
		return errors.Join(tx.Table(table).Migrator().CreateTable(&note{}), err)
	}}
}

// stockBeforeStartPasswords creates the tables of a module before v0.14: the users have no must_change_password.
func stockBeforeStartPasswords(t *testing.T, db *gorm.DB) {
	t.Helper()
	type user struct {
		ID, Name, Role, PasswordHash string
		Active                       bool
		CreatedAt, UpdatedAt         time.Time
	}
	type session struct {
		ID, UserID string
		CreatedAt  time.Time
		EndedAt    *time.Time
	}
	err := errors.Join(db.Table("users").Migrator().CreateTable(&user{}), db.Table("sessions").Migrator().CreateTable(&session{}),
		messaging.CreateOutboxTable(db))
	if err != nil {
		t.Fatalf("given: stock: %v", err)
	}
}

// databaseWith is an empty database, or one with the stock (nil: none).
func databaseWith(t *testing.T, stock func(*testing.T, *gorm.DB)) *gorm.DB {
	t.Helper()
	db := databasetest.Empty(t, databasetest.URL(t))
	if stock != nil {
		stock(t, db)
	}
	return db
}

// columnsOf are the names of the columns of the table (none if it does not exist).
func columnsOf(t *testing.T, db *gorm.DB, table string) []string {
	t.Helper()
	names := []string{}
	if !db.Migrator().HasTable(table) {
		return names
	}
	types, err := db.Migrator().ColumnTypes(table)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range types {
		names = append(names, c.Name())
	}
	return names
}

// booked are the IDs in the bookkeeping, in their order (none if it does not exist).
func booked(t *testing.T, db *gorm.DB, table string) []string {
	t.Helper()
	ids := []string{}
	if !db.Migrator().HasTable(table) {
		return ids
	}
	if err := db.Table(table).Order(clause.OrderByColumn{Column: clause.Column{Name: "id"}}).Pluck("id", &ids).Error; err != nil {
		t.Fatal(err)
	}
	return ids
}

// idsOf are the IDs of the migrations of the set.
func idsOf(set database.MigrationSet) []string {
	ids := []string{}
	for _, m := range set.Migrations {
		ids = append(ids, m.ID)
	}
	return ids
}

// 050 TC-010 (ersetzt 012 TC-029) — migrations as Go code: those of the module first, those of the project after them,
// booked apart; a failing one leaves nothing and ends the run (S-009, S-010).
func TestTC050_010_ModuleFirstBookedApart(t *testing.T) {
	failure := errors.New("test failure")
	kit := migrations.Kit()
	threeOfKit := database.MigrationSet{Table: kit.Table, Migrations: []database.Migration{
		creates("0001_first", "first", nil), creates("0002_second", "second", failure), creates("0003_third", "third", nil)}}
	cases := []struct {
		name        string
		stock       func(*testing.T, *gorm.DB) // nil: an empty database
		kit         database.MigrationSet
		own         []database.Migration
		wantErr     []string // what the error names; none: success
		wantKit     []string
		wantProject []string
		there, gone []string // tables
	}{
		{"none of the project", nil, kit, nil, nil, idsOf(kit), nil, []string{"users", "sessions", "event_outbox"}, nil},
		{"one of the project", nil, kit, []database.Migration{creates("0001_note", "note", nil)}, nil, idsOf(kit), []string{"0001_note"},
			[]string{"users", "note"}, nil},
		{"the second of three of the module fails", nil, threeOfKit, []database.Migration{creates("0001_note", "note", nil)}, []string{"0002_second"},
			[]string{"0001_first"}, nil, []string{"first"}, []string{"second", "third", "note"}},
		{"the one of the project fails", nil, kit, []database.Migration{creates("0001_note", "note", failure)}, []string{"0001_note"},
			idsOf(kit), nil, []string{"users"}, []string{"note"}},
		{"a stock without the column of the start password", stockBeforeStartPasswords, kit, []database.Migration{creates("0001_note", "note", nil)},
			[]string{idsOf(kit)[0], "v0.15.1"}, nil, nil, []string{"users", "sessions", "event_outbox"}, []string{"note"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: an empty database or the stock of the case, the migrations of module and project of the case
			db := databaseWith(t, tc.stock)
			columns := columnsOf(t, db, "users")

			// when: the migrations run
			err := database.Migrate(context.Background(), db, tc.kit, migrations.Project(tc.own))

			// then
			if len(tc.wantErr) == 0 && err != nil {
				t.Fatalf("migrations failed: %v", err)
			}
			for _, want := range tc.wantErr {
				if err == nil || !strings.Contains(err.Error(), want) {
					t.Fatalf("error %v, want one naming %s", err, want)
				}
			}
			if got := columnsOf(t, db, "users"); tc.stock != nil && !slices.Equal(got, columns) {
				t.Errorf("columns of users %v, want %v", got, columns)
			}
			if got := booked(t, db, migrations.KitTable); !slices.Equal(got, tc.wantKit) {
				t.Errorf("booked for the module %v, want %v", got, tc.wantKit)
			}
			if got := booked(t, db, migrations.ProjectTable); !slices.Equal(got, tc.wantProject) {
				t.Errorf("booked for the project %v, want %v", got, tc.wantProject)
			}
			for _, table := range tc.there {
				if !db.Migrator().HasTable(table) {
					t.Errorf("table %s is missing", table)
				}
			}
			for _, table := range tc.gone {
				if db.Migrator().HasTable(table) {
					t.Errorf("table %s is there", table)
				}
			}
		})
	}
}
