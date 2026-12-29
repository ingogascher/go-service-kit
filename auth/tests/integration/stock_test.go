package integration

import (
	"bytes"
	"context"
	"net/http"
	"os"
	"reflect"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5" // policy: allow — spielt den Bestand aus pg_dump ein
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/ingogascher/go-service-kit/auth"
	"github.com/ingogascher/go-service-kit/auth/tests/support"
	"github.com/ingogascher/go-service-kit/database/databasetest"
)

// Berta, the admin in the stock of v0.15.1.
const (
	bertaID     = "ebb2d632-fc02-46ae-8f8e-394a9be1dfde"
	bertaSecret = "berta-geheim-2026"
)

// stockColumns are the columns of the tables in v0.15.1.
var stockColumns = map[string][]string{
	"users":        {"id", "name", "role", "active", "password_hash", "created_at", "updated_at", "must_change_password"},
	"sessions":     {"id", "user_id", "created_at", "ended_at"},
	"event_outbox": {"position", "id", "name", "occurred_at", "body", "trace"},
}

// stock is what the database of v0.15.1 holds: the rows of a table in the order of its first column, and the types of
// its columns.
type stock struct {
	rows  map[string][]map[string]any
	types map[string]map[string]string
}

// loadStock puts the database of v0.15.1 (testdata/bestand-0.15.1.sql) in place of the disposable one.
func loadStock(t *testing.T) *gorm.DB {
	t.Helper()
	db := databasetest.Empty(t, databasetest.URL(t))
	dump, err := os.ReadFile("testdata/bestand-0.15.1.sql")
	if err != nil {
		t.Fatal(err)
	}
	conn, err := pgx.Connect(t.Context(), databasetest.URL(t))
	if err != nil {
		t.Fatalf("given: %v", err)
	}
	defer func() { _ = conn.Close(context.WithoutCancel(t.Context())) }()
	if _, err := conn.Exec(t.Context(), string(dump)); err != nil { // policy: allow — spielt den Bestand aus pg_dump ein
		t.Fatalf("given: stock: %v", err)
	}
	return db
}

func readStock(t *testing.T, db *gorm.DB) stock {
	t.Helper()
	s := stock{rows: map[string][]map[string]any{}, types: map[string]map[string]string{}}
	for table, columns := range stockColumns {
		rows := []map[string]any{}
		if err := db.Table(table).Select(columns).Order(clause.OrderByColumn{Column: clause.Column{Name: columns[0]}}).Find(&rows).Error; err != nil {
			t.Fatalf("%s: %v", table, err)
		}
		s.rows[table] = rows
		types, err := db.Migrator().ColumnTypes(table)
		if err != nil {
			t.Fatalf("%s: %v", table, err)
		}
		s.types[table] = map[string]string{}
		for _, c := range types {
			if slices.Contains(columns, c.Name()) {
				s.types[table][c.Name()] = c.DatabaseTypeName()
			}
		}
	}
	return s
}

// takeNewSessions takes the sessions that are not in before out of the stock and returns their users.
func (s stock) takeNewSessions(before stock) []any {
	users := []any{}
	s.rows["sessions"] = slices.DeleteFunc(s.rows["sessions"], func(row map[string]any) bool {
		isNew := !slices.ContainsFunc(before.rows["sessions"], func(old map[string]any) bool { return old["id"] == row["id"] })
		if isNew {
			users = append(users, row["user_id"])
		}
		return isNew
	})
	return users
}

// 050 TC-005 — a database of the version before keeps its users, sessions and waiting events (S-010).
func TestTC050_005_StockOfTheVersionBefore(t *testing.T) {
	databasetest.OnlyPostgres(t, "Bestand aus Postgres")
	cases := []struct {
		name string
		runs int
	}{{"once", 1}, {"twice", 2}}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: the database of v0.15.1 (admin Berta, carl deactivated, dora with a start password, an open and an ended
			// session, two waiting events), migrated as often as the case says
			db := loadStock(t)
			before := readStock(t, db)
			env := support.BaseEnv()
			env["DATABASE_URL"] = databasetest.URL(t)
			getenv := func(k string) string { return env[k] }
			for range tc.runs {
				if err := auth.Migrate(t.Context(), getenv, &bytes.Buffer{}, auth.Options{}); err != nil {
					t.Fatalf("given: migration: %v", err)
				}
			}
			service, err := auth.New(t.Context(), getenv, discard(), auth.Options{})
			if err != nil {
				t.Fatalf("given: service does not start: %v", err)
			}
			t.Cleanup(service.Close)
			a := &support.App{App: service, Handler: service.Handler()}

			// when: "berta" signs in with the old password
			w := a.Login("berta", bertaSecret, "")

			// then
			if w.Code != http.StatusOK {
				t.Fatalf("status %d, want 200: %s", w.Code, w.Body)
			}
			after := readStock(t, db)
			if added := after.takeNewSessions(before); !slices.Equal(added, []any{bertaID}) {
				t.Errorf("new sessions of %v, want one of Berta", added)
			}
			for table := range stockColumns {
				if !reflect.DeepEqual(after.rows[table], before.rows[table]) {
					t.Errorf("%s changed:\nbefore %v\nafter  %v", table, before.rows[table], after.rows[table])
				}
				if !reflect.DeepEqual(after.types[table], before.types[table]) {
					t.Errorf("column types of %s changed: before %v, after %v", table, before.types[table], after.types[table])
				}
			}
			taken := a.Do(http.MethodPost, "/auth/users", map[string]string{"name": "BERTA", "role": "user", "password": claraSecret},
				support.IssuedToken(w), "")
			if taken.Code != http.StatusConflict {
				t.Errorf("creating BERTA: status %d, want 409", taken.Code)
			}
		})
	}
}
