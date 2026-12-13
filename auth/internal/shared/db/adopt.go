package db

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// adoptedVersions are the migrations an auth service before the module (my-claude-template up to 0.8) booked in
// schema_migrations; they are the module's 0001–0003.
var adoptedVersions = []int{1, 2, 3}

// adopt moves the bookkeeping of a database from before the module: while the module has no bookkeeping yet and the
// database already has users, versions 1–3 move from schema_migrations into the module's bookkeeping; the project's
// own migrations stay booked where they are (S-039). Nothing to do on an empty or adopted database.
func adopt(ctx context.Context, pool *pgxpool.Pool) error {
	return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		var moduleBooked, oldBooked, users bool
		err := tx.QueryRow(ctx, `SELECT to_regclass($1) IS NOT NULL, to_regclass($2) IS NOT NULL, to_regclass('users') IS NOT NULL`,
			ModuleTable, ProjectTable).Scan(&moduleBooked, &oldBooked, &users)
		if err != nil || moduleBooked || !oldBooked || !users {
			return wrapAdopt(err)
		}
		module, project := pgx.Identifier{ModuleTable}.Sanitize(), pgx.Identifier{ProjectTable}.Sanitize()
		steps := []string{
			"CREATE TABLE " + module + " (version integer PRIMARY KEY, applied_at timestamptz NOT NULL DEFAULT now())",
			"INSERT INTO " + module + " (version, applied_at) SELECT version, applied_at FROM " + project + " WHERE version = ANY($1)",
			"DELETE FROM " + project + " WHERE version = ANY($1)",
		}
		for i, step := range steps {
			args := []any{adoptedVersions}
			if i == 0 {
				args = nil
			}
			if _, err := tx.Exec(ctx, step, args...); err != nil {
				return wrapAdopt(err)
			}
		}
		return nil
	})
}

func wrapAdopt(err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("migrate: adopt the bookkeeping from before the module: %w", err)
}
