package gateway

import (
	"fmt"

	"github.com/ingogascher/go-service-kit/tokencheck"
)

// Validate checks the configuration: the role set (role names, none twice), a project address and positive limits.
// The error names the setting.
func (c Config) Validate() error {
	if err := tokencheck.CheckRoles(c.Roles); err != nil {
		return err
	}
	if c.ProjectURL == nil {
		return fmt.Errorf("gateway: ProjectURL is required")
	}
	if c.IdleTimeout <= 0 {
		return fmt.Errorf("gateway: IdleTimeout (AUTH_IDLE_TIMEOUT) must be positive, is %s", c.IdleTimeout)
	}
	if c.MaxBodyBytes <= 0 {
		return fmt.Errorf("gateway: MaxBodyBytes (GATEWAY_MAX_BODY_BYTES) must be positive, is %d", c.MaxBodyBytes)
	}
	return nil
}

// check checks the configuration and the route table: no route twice (method and path), every upstream with a valid
// address. The error names the route or the upstream service.
func check(cfg Config, routes []Route) error {
	if err := cfg.Validate(); err != nil {
		return err
	}
	seen := make(map[string]bool, len(routes))
	for _, r := range routes {
		key := r.Method + " " + r.Path
		if seen[key] {
			return fmt.Errorf("gateway: route %s twice in the route table", key)
		}
		seen[key] = true
	}
	for _, name := range upstreams(routes) {
		if err := checkUpstream(cfg, name); err != nil {
			return err
		}
	}
	return checkUpstream(cfg, UpstreamAuth)
}

// checkUpstream checks that the upstream service has an http(s) address.
func checkUpstream(cfg Config, name string) error {
	u := cfg.Upstreams[name]
	if u == nil {
		return fmt.Errorf("gateway: upstream %s has no address (%s)", name, UpstreamVariable(name))
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("gateway: upstream %s: not an http(s) address: %q (%s)", name, u.String(), UpstreamVariable(name))
	}
	return nil
}
