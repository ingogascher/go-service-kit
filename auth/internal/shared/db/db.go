// Package db opens the database of the auth service and applies migrations: numbered SQL files (NNNN_name.sql), each
// applied once in its own transaction and recorded in the bookkeeping table of its set. The module's migrations are
// embedded in the binary; a project adds its own as a second set with its own bookkeeping. An applied file never
// changes; a change is a new file.
package db

import (
	"context"
	"embed"
	"fmt"
	"io/fs"

	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/*.sql
var migrations embed.FS

// migrationLock is the advisory lock that keeps two migration runs apart.
const migrationLock = 7_006_001

// Set is a set of migrations with its own bookkeeping table; Files holds NNNN_name.sql at its root.
type Set struct {
	Name  string
	Table string
	Files fs.FS
}

// Module is the set of the module's own migrations.
// ModuleTable is the bookkeeping of the module's migrations, apart from the project's (schema_migrations).
const ModuleTable = "go_service_kit_migrations"

// ProjectTable is the bookkeeping of the project's migrations.
const ProjectTable = "schema_migrations"

func Module() Set {
	files, _ := fs.Sub(migrations, "migrations") // a fixed directory of the embedded files
	return Set{Name: "go-service-kit", Table: ModuleTable, Files: files}
}

// Project is the set of the project's own migrations.
func Project(files fs.FS) Set {
	return Set{Name: "project", Table: ProjectTable, Files: files}
}

// Open connects to the database.
func Open(ctx context.Context, url string) (*pgxpool.Pool, error) {
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		return nil, fmt.Errorf("database: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("database: %w", err)
	}
	return pool, nil
}

// Migrate applies every migration of the module that is not applied yet, in the order of its number.
func Migrate(ctx context.Context, pool *pgxpool.Pool) error {
	return Run(ctx, pool, Module())
}

// Run applies the sets in their order; a failing migration stops the run, the sets before stay applied.
func Run(ctx context.Context, pool *pgxpool.Pool, sets ...Set) error {
	conn, err := pool.Acquire(ctx)
	if err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	defer conn.Release()
	if _, err := conn.Exec(ctx, "SELECT pg_advisory_lock($1)", migrationLock); err != nil {
		return fmt.Errorf("migrate: lock: %w", err)
	}
	defer conn.Exec(context.WithoutCancel(ctx), "SELECT pg_advisory_unlock($1)", migrationLock) //nolint:errcheck // released with the session anyway
	if err := adopt(ctx, pool); err != nil {
		return err
	}
	for _, set := range sets {
		if err := applySet(ctx, pool, set); err != nil {
			return err
		}
	}
	return nil
}
