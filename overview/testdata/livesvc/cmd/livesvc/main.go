// Command livesvc is the live service of the project: the entry of the module with its role set and route table.
package main

import (
	"net/http"

	"github.com/ingogascher/go-service-kit/live"
	"github.com/ingogascher/go-service-kit/tokencheck"
)

func main() { live.Main(live.Project{Roles: tokencheck.AllRoles, Routes: routes}) }

// routes is the route table: the live channel for admin.
func routes(hub http.Handler) []tokencheck.Route {
	return []tokencheck.Route{
		{Pattern: "GET /live/events", Roles: []tokencheck.Role{tokencheck.RoleAdmin}, Handler: hub},
	}
}
