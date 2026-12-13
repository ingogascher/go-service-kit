// Package auth is the auth part of the fixture module.
package auth

import (
	"net/http"

	"github.com/ingogascher/go-service-kit/auth/internal/features/login"
	"github.com/ingogascher/go-service-kit/tokencheck"
)

// Options are the extensions of a project.
type Options struct{}

// routes is the route table of the auth part.
func routes() []tokencheck.Route {
	return []tokencheck.Route{
		{Pattern: "POST /auth/login", Public: true, Handler: login.Handler()},
		{Pattern: "GET /auth/users", Roles: []tokencheck.Role{tokencheck.RoleAdmin}, Handler: http.NotFoundHandler()},
	}
}

// Main runs the auth part.
func Main(Options) {
	// The routes are served here.
	_ = routes()
}
