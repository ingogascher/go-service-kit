package db

import (
	"context"
	"fmt"
	"io/fs"
	"sort"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// applySet applies the migrations of the set that are not recorded in its table yet.
func applySet(ctx context.Context, pool *pgxpool.Pool, set Set) error {
	if set.Files == nil {
		return nil
	}
	files, err := fs.Glob(set.Files, "*.sql")
	if err != nil {
		return err
	}
	sort.Strings(files)
	if _, err := pool.Exec(ctx, "CREATE TABLE IF NOT EXISTS "+pgx.Identifier{set.Table}.Sanitize()+` (
		version integer PRIMARY KEY, applied_at timestamptz NOT NULL DEFAULT now())`); err != nil {
		return fmt.Errorf("migrate (%s): %w", set.Name, err)
	}
	for _, file := range files {
		if err := apply(ctx, pool, set, file); err != nil {
			return err
		}
	}
	return nil
}

func version(file string) (int, error) {
	number, _, _ := strings.Cut(file, "_")
	return strconv.Atoi(number)
}

func apply(ctx context.Context, pool *pgxpool.Pool, set Set, file string) error {
	v, err := version(file)
	if err != nil {
		return fmt.Errorf("migrate (%s): %s: no number: %w", set.Name, file, err)
	}
	sql, err := fs.ReadFile(set.Files, file)
	if err != nil {
		return err
	}
	table := pgx.Identifier{set.Table}.Sanitize()
	return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		var done bool
		if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM "+table+" WHERE version = $1)", v).Scan(&done); err != nil {
			return fmt.Errorf("migrate (%s): %s: %w", set.Name, file, err)
		}
		if done {
			return nil
		}
		if _, err := tx.Exec(ctx, string(sql)); err != nil {
			return fmt.Errorf("migrate (%s): %s: %w", set.Name, file, err)
		}
		_, err := tx.Exec(ctx, "INSERT INTO "+table+" (version) VALUES ($1)", v)
		return err
	})
}
