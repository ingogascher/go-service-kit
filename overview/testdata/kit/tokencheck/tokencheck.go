// Package tokencheck is the token check of the fixture module.
package tokencheck

import "net/http"

// Role is a role.
type Role string

// RoleAdmin is the admin.
const RoleAdmin Role = "admin"

// Route is an entry of a route table.
type Route struct {
	Pattern string
	Public  bool
	Roles   []Role
	Handler http.Handler
}
