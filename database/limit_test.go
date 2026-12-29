package database_test

import (
	"context"
	"net"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/ingogascher/go-service-kit/database"
	"github.com/ingogascher/go-service-kit/database/databasetest"
)

// 072 TC-002 — a server that never answers: opening the database ends after three seconds, whatever the URL says
// (S-002, S-004, S-005).
func TestTC072_002_ServerThatNeverAnswers(t *testing.T) {
	// given: the kernel accepts the connections of the listener, nobody answers them
	server, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("given: %v", err)
	}
	t.Cleanup(func() { _ = server.Close() })
	url := "postgresql://test:test@" + server.Addr().String() + "/test?connect_timeout=10"
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
	defer cancel()

	// when
	start := time.Now()
	_, err = database.Open(ctx, url)
	took := time.Since(start)

	// then
	if err == nil {
		t.Error("no error")
	}
	if took < 3*time.Second || took >= 5*time.Second {
		t.Errorf("ended after %s, want 3 to 5 seconds", took)
	}
}

// 072 TC-003 — a query of a migration may take longer than three seconds (S-004).
func TestTC072_003_LongMigration(t *testing.T) {
	databasetest.OnlyPostgres(t, "nur Postgres hat die Grenze")
	// given
	db := databasetest.Empty(t, databasetest.URL(t))
	long := database.MigrationSet{Table: "test_migrations", Migrations: []database.Migration{{ID: "0001_long", Up: func(tx *gorm.DB) error {
		return tx.Exec("SELECT pg_sleep(4)").Error // policy: allow — nur so dauert eine Abfrage vier Sekunden
	}}}}

	// when
	err := database.Migrate(t.Context(), db, long)

	// then
	if err != nil {
		t.Fatalf("migrate: %v", err)
	}
	var applied []string
	if err := db.Table(long.Table).Pluck("id", &applied).Error; err != nil || len(applied) != 1 || applied[0] != "0001_long" {
		t.Errorf("applied %v (%v), want 0001_long", applied, err)
	}
}
