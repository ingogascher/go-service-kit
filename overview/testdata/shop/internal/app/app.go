// Package app wires the shop: database, broker and the routes of the slices.
package app

import (
	"github.com/jackc/pgx/v5/pgxpool"

	"bausteine/server"
	"bausteine/tokencheck"

	"shop/internal/features/notify"
	"shop/internal/features/orders"
	"shop/internal/features/sessionlist"
)

// routes are the routes of the shop with the roles allowed; nil roles: without sign-in.
func routes(pool *pgxpool.Pool) []tokencheck.Route {
	return []tokencheck.Route{
		{Pattern: "GET /orders", Roles: tokencheck.AllRoles, Handler: orders.List(pool)},
		{Pattern: "POST /orders", Roles: []tokencheck.Role{tokencheck.RoleAdmin}, Handler: orders.Create(pool)},
		{Pattern: "GET /sessions", Handler: sessionlist.Sessions(pool)},
	}
}

// Run starts the shop.
func Run() {
	notify.Start()
	server.Serve(nil, nil, ":8080", nil)
}
