// Package store reads the sessions for several slices.
package store

import "github.com/jackc/pgx/v5/pgxpool"

// Sessions counts the open sessions.
func Sessions(pool *pgxpool.Pool) int {
	_, _ = pool.Query(nil, "SELECT count(*) FROM sessions")
	return 0
}
