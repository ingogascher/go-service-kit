// Package databasetest gives a test an empty database: a SQLite file of its own, or, with TEST_DATABASE_URL, the
// disposable PostgreSQL database named there. So the same tests run without a database server and against PostgreSQL.
package databasetest

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gorm.io/gorm"

	"github.com/ingogascher/go-service-kit/database"
)

// URL is the database of the test: the one of TEST_DATABASE_URL, or a new SQLite file.
func URL(t *testing.T) string {
	t.Helper()
	if url := os.Getenv("TEST_DATABASE_URL"); url != "" {
		return url
	}
	return "sqlite:" + filepath.Join(t.TempDir(), "test.db")
}

// Empty is the database of the URL without any table.
func Empty(t *testing.T, url string) *gorm.DB {
	t.Helper()
	db, err := database.Open(context.Background(), url)
	if err != nil {
		t.Fatalf("given: %v", err)
	}
	t.Cleanup(func() { _ = database.Close(db) })
	if strings.HasPrefix(url, "sqlite:") {
		return db // a new file
	}
	for _, step := range []string{"DROP SCHEMA public CASCADE", "CREATE SCHEMA public"} {
		if err := db.Exec(step).Error; err != nil { // policy: allow — leert die Wegwerf-Datenbank von Postgres
			t.Fatalf("given: reset: %v", err)
		}
	}
	return db
}

// OnlyPostgres skips the test without TEST_DATABASE_URL; the reason tells what only PostgreSQL can show.
func OnlyPostgres(t *testing.T, reason string) {
	t.Helper()
	if os.Getenv("TEST_DATABASE_URL") == "" {
		t.Skip("nur auf Postgres: " + reason)
	}
}
