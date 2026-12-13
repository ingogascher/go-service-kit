// Package orders lists orders. It also creates them.
package orders

import (
	"net/http"

	"github.com/jackc/pgx/v5/pgxpool"

	"bausteine/tokencheck"

	"shop/internal/shared/store"
)

// Order is an order of a customer.
// overview:data
type Order struct {
	ID       string
	Customer string
	Total    int
}

// createdEvent is sent for every new order.
const createdEvent = "a.created.v1"

// List lists the orders.
func List(pool *pgxpool.Pool) http.Handler {
	_, _ = pool.Query(nil, "SELECT id, customer, total FROM users")
	_ = store.Sessions(pool)
	_ = tokencheck.RoleAdmin
	return nil
}

// Create creates an order and sends createdEvent.
func Create(pool *pgxpool.Pool) http.Handler {
	_ = createdEvent
	return nil
}
