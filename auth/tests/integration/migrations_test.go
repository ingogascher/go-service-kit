package integration

import (
	"context"
	"io/fs"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ingogascher/go-service-kit/auth/internal/shared/db"
	"github.com/ingogascher/go-service-kit/postgres"
)

// projectFiles are the project migrations of a fixture under testdata/ (nil: none).
func projectFiles(dir string) fs.FS {
	if dir == "" {
		return nil
	}
	return os.DirFS("testdata/" + dir)
}

// emptyDatabase is the disposable database without any table.
func emptyDatabase(t *testing.T) *pgxpool.Pool {
	t.Helper()
	pool, err := postgres.Open(context.Background(), os.Getenv("TEST_DATABASE_URL"))
	if err != nil {
		t.Fatalf("given: %v", err)
	}
	t.Cleanup(pool.Close)
	if _, err := pool.Exec(context.Background(), "DROP SCHEMA public CASCADE; CREATE SCHEMA public"); err != nil {
		t.Fatalf("given: reset: %v", err)
	}
	return pool
}

// oldDatabase is the old database (standard test data): the auth service of the template just before the switch.
func oldDatabase(t *testing.T) *pgxpool.Pool {
	t.Helper()
	pool := emptyDatabase(t)
	sql, err := os.ReadFile("testdata/bestand.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(context.Background(), string(sql)); err != nil {
		t.Fatalf("given: old database: %v", err)
	}
	return pool
}

// oldDatabaseMigrated is the old database after the migration step of TC-030.
func oldDatabaseMigrated(t *testing.T) *pgxpool.Pool {
	t.Helper()
	pool := oldDatabase(t)
	if err := db.Run(context.Background(), pool, db.Module(), db.Project(projectFiles("projekt-bestand"))); err != nil {
		t.Fatalf("given: migration step: %v", err)
	}
	return pool
}

// tableExists tells whether the table exists.
func tableExists(t *testing.T, pool *pgxpool.Pool, name string) bool {
	t.Helper()
	var ok bool
	if err := pool.QueryRow(context.Background(), "SELECT to_regclass($1) IS NOT NULL", name).Scan(&ok); err != nil {
		t.Fatal(err)
	}
	return ok
}

// recorded are the versions in the bookkeeping table (none if it does not exist).
func recorded(t *testing.T, pool *pgxpool.Pool, table string) []int {
	t.Helper()
	if !tableExists(t, pool, table) {
		return nil
	}
	rows, err := pool.Query(context.Background(), "SELECT version FROM "+pgx.Identifier{table}.Sanitize()+" ORDER BY version")
	if err != nil {
		t.Fatal(err)
	}
	versions, err := pgx.CollectRows(rows, pgx.RowTo[int])
	if err != nil {
		t.Fatal(err)
	}
	return versions
}

// moduleVersions are the numbers of the module's own migrations.
func moduleVersions(t *testing.T) []int {
	t.Helper()
	files, err := fs.Glob(db.Module().Files, "*.sql")
	if err != nil {
		t.Fatal(err)
	}
	var out []int
	for _, f := range files {
		n, err := strconv.Atoi(strings.SplitN(f, "_", 2)[0])
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, n)
	}
	return out
}

// 012 TC-029 — migrations: the module first, booked apart (S-036, S-037, S-038).
func TestTC012_029_ModuleFirstBookedApart(t *testing.T) { //nolint:gocyclo // one table of cases, each with its own check
	cases := []struct {
		name          string
		failingModule bool
		project       string // fixture of the project migrations ("" none)
		wantErr       string // "" success
	}{
		{"no project migrations", false, "", ""},
		{"project migration 0001", false, "projekt-notiz", ""},
		{"a module migration fails", true, "projekt-notiz", "0002_kaputt.sql"},
		{"project migration 0001 fails", false, "projekt-notiz-kaputt", "0001_notiz.sql"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: an empty disposable database; the module's migrations (or those of the fixture with a failing one)
			pool := emptyDatabase(t)
			module := db.Module()
			if tc.failingModule {
				module.Files = os.DirFS("testdata/modul-kaputt")
			}

			// when: the migration step runs
			err := db.Run(context.Background(), pool, module, db.Project(projectFiles(tc.project)))

			// then
			project := db.Project(nil).Table
			switch {
			case tc.wantErr == "" && err != nil:
				t.Fatalf("migration step failed: %v", err)
			case tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)):
				t.Fatalf("error %v, want one naming %s", err, tc.wantErr)
			}
			switch tc.name {
			case "no project migrations":
				if !tableExists(t, pool, "users") || !slices.Equal(recorded(t, pool, module.Table), moduleVersions(t)) {
					t.Fatalf("module tables or bookkeeping missing: %v", recorded(t, pool, module.Table))
				}
			case "project migration 0001":
				if !tableExists(t, pool, "notiz") || !slices.Equal(recorded(t, pool, project), []int{1}) ||
					!slices.Equal(recorded(t, pool, module.Table), moduleVersions(t)) {
					t.Fatalf("notiz %v, project %v, module %v", tableExists(t, pool, "notiz"), recorded(t, pool, project), recorded(t, pool, module.Table))
				}
			case "a module migration fails":
				if tableExists(t, pool, "notiz") {
					t.Fatal("the project migration ran")
				}
			case "project migration 0001 fails":
				if !tableExists(t, pool, "users") || !slices.Equal(recorded(t, pool, module.Table), moduleVersions(t)) {
					t.Fatal("the module's migrations are not applied")
				}
			}
		})
	}
}

// 012 TC-030 — switch of an old database (S-038, S-039).
func TestTC012_030_SwitchOfAnOldDatabase(t *testing.T) {
	// given: the old database; project migrations: the adopted 0004 (profile) and a new 0001 (notiz)
	pool := oldDatabase(t)

	// when: the migration step runs
	err := db.Run(context.Background(), pool, db.Module(), db.Project(projectFiles("projekt-bestand")))

	// then
	if err != nil {
		t.Fatalf("migration step failed: %v", err)
	}
	ctx := context.Background()
	var users, open, events, profiles int
	var roles string
	if err := pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM users), (SELECT string_agg(name || ':' || role, ',' ORDER BY name) FROM users),
		(SELECT count(*) FROM sessions WHERE ended_at IS NULL), (SELECT count(*) FROM event_outbox), (SELECT count(*) FROM profile)`).
		Scan(&users, &roles, &open, &events, &profiles); err != nil {
		t.Fatal(err)
	}
	if users != 4 || roles != "admin:admin,anna:user,bernd:user,gast:guest" || open != 1 || events != 1 {
		t.Fatalf("users %d (%s), open sessions %d, events %d", users, roles, open, events)
	}
	if profiles != 1 {
		t.Fatalf("%d rows in profile, want 1 (0004 ran again)", profiles)
	}
	if !tableExists(t, pool, "notiz") {
		t.Fatal("notiz missing")
	}
}
