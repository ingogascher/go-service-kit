package gateway

import (
	"fmt"

	"github.com/ingogascher/go-service-kit/tokencheck"
)

// Route is an entry of the route table of a gateway: method and path pattern (net/http ServeMux syntax; a trailing
// slash covers the subtree), the upstream service, and whether it is reachable without a token. A route without
// Public needs a valid token. It names no roles: the gateway authenticates, the services authorize.
type Route struct {
	Method   string
	Path     string
	Upstream string
	Public   bool
}

// Project is what a project gives its gateway in code: the route table, the role set (nil: admin, user, guest) and the
// lifetimes. Addresses and the other settings come from the environment (LoadConfig).
type Project struct {
	Routes []Route
	Roles  []tokencheck.Role
	// Lifetimes: the gateway uses IdleTimeout (renewal window, cookie age); set in code it takes precedence over
	// AUTH_IDLE_TIMEOUT. The auth service needs the same value (auth.Options.Lifetimes or the common variable).
	Lifetimes tokencheck.Lifetimes
}

// Config is the configuration the gateway of the project runs with: the environment (LoadConfig, with the upstreams of
// the route table) and the settings of the project in code, which take precedence. A negative lifetime is an error
// naming it.
func (p Project) Config(getenv func(string) string) (Config, error) {
	cfg, err := LoadConfig(getenv, upstreams(p.Routes)...)
	if err != nil {
		return cfg, err
	}
	if err := p.Lifetimes.Check(); err != nil {
		return cfg, fmt.Errorf("gateway: %w", err)
	}
	cfg.Roles = p.Roles
	if p.Lifetimes.IdleTimeout != 0 {
		cfg.IdleTimeout = p.Lifetimes.IdleTimeout
	}
	return cfg, nil
}
