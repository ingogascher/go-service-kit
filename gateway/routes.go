package gateway

import (
	"fmt"
	"time"

	"github.com/ingogascher/go-service-kit/tokencheck"
)

// Route is an entry of the route table of a gateway: method and path pattern (net/http ServeMux syntax; a trailing
// slash covers the subtree), the upstream service, and whether it is reachable without a token. A route without
// Public needs a valid token; with Roles, the role of the token must be one of them (else 403 forbidden).
type Route struct {
	Method   string
	Path     string
	Upstream string
	Public   bool
	// Roles are the roles of the route: one of them is enough. Empty: every role of the role set (a signed-in route).
	// Every role must be in the role set; a public route names none.
	Roles []tokencheck.Role
	// StripPrefix forwards the path without the route's path (which ends with "/") and sets X-Forwarded-Prefix to it.
	StripPrefix bool
	// MaxBodyBytes is the limit of the request body of the route (nil: Config.MaxBodyBytes); positive.
	MaxBodyBytes *int64
	// ReadTimeout is how long head and body of a request of the route may take (nil: the read timeout of the server,
	// 15 s); positive. The head still has to arrive within the head timeout of the server.
	ReadTimeout *time.Duration
	// WithoutToken keeps the token from the service (default: it gets it as bearer token); the gateway checks sign-in and
	// roles as usual. For a web interface the project does not control (e.g. Grafana).
	WithoutToken bool
	// PassAuthorization lets the Authorization header of the client reach the service (default: replaced by
	// the token); the service then gets no token, with or without WithoutToken.
	PassAuthorization bool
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
