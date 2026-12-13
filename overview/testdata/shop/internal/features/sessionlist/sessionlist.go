// Package sessionlist shows the open sessions.
package sessionlist

import (
	"net/http"

	"github.com/jackc/pgx/v5/pgxpool"

	"shop/internal/shared/store"
)

// Sessions shows the open sessions.
func Sessions(pool *pgxpool.Pool) http.Handler {
	_ = store.Sessions(pool)
	return nil
}
