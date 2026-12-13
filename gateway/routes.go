package gateway

import "github.com/ingogascher/go-service-kit/tokencheck"

// Route is an entry of the route table of a gateway: method and path pattern (net/http ServeMux syntax; a trailing
// slash covers the subtree), the upstream service, and whether it is reachable without a token. A route without
// Public needs a valid token. It names no roles: the gateway authenticates, the services authorize.
type Route struct {
	Method   string
	Path     string
	Upstream string
	Public   bool
}

// Project is what a project gives its gateway in code: the route table and the role set (nil: admin, user, guest).
// Addresses and the other settings come from the environment (LoadConfig).
type Project struct {
	Routes []Route
	Roles  []tokencheck.Role
}
