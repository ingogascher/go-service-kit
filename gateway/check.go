package gateway

import (
	"fmt"
	"strings"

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

// check checks the configuration and the route table: every route with method, path and upstream, no route twice
// (method and path), the settings of each route consistent (checkRoute), every upstream with a valid address. The error
// names the route or the upstream service.
func check(cfg Config, routes []Route) error {
	if err := cfg.Validate(); err != nil {
		return err
	}
	seen := make(map[string]bool, len(routes))
	for i, r := range routes {
		key := r.Method + " " + r.Path
		if r.Method == "" || r.Path == "" || r.Upstream == "" {
			return fmt.Errorf("gateway: route %d (%s -> %q) needs method, path and upstream", i+1, key, r.Upstream)
		}
		if seen[key] {
			return fmt.Errorf("gateway: route %s twice in the route table", key)
		}
		seen[key] = true
		if err := checkRoute(r, tokencheck.Config{Roles: cfg.Roles}.RoleSet()); err != nil {
			return err
		}
	}
	for _, name := range upstreams(routes) {
		if err := checkUpstream(cfg, name); err != nil {
			return err
		}
	}
	return checkUpstream(cfg, UpstreamAuth)
}

// checkUpstream checks that the upstream service has an http(s) address with a host.
func checkUpstream(cfg Config, name string) error {
	u := cfg.Upstreams[name]
	if u == nil {
		return fmt.Errorf("gateway: upstream %s has no address (%s)", name, UpstreamVariable(name))
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return fmt.Errorf("gateway: upstream %s: not an http(s) address: %q (%s)", name, u.String(), UpstreamVariable(name))
	}
	return nil
}

// checkRoute checks the settings of one route: its roles in the role set and none on a public route, a prefix route
// as fixed subtree (checkPrefixPath), a positive own limit and read timeout. The error names the route and the setting.
func checkRoute(r Route, roleSet []tokencheck.Role) error {
	key := r.Method + " " + r.Path
	if r.Public && len(r.Roles) > 0 {
		return fmt.Errorf("gateway: route %s is public and names roles (Roles)", key)
	}
	for _, role := range r.Roles {
		if !tokencheck.InSet(role, roleSet) {
			return fmt.Errorf("gateway: route %s names the role %q, which is not in the role set (Roles)", key, role)
		}
	}
	if r.StripPrefix {
		if err := checkPrefixPath(key, r.Path); err != nil {
			return err
		}
	}
	if r.MaxBodyBytes != nil && *r.MaxBodyBytes <= 0 {
		return fmt.Errorf("gateway: route %s: MaxBodyBytes must be positive, is %d", key, *r.MaxBodyBytes)
	}
	if r.ReadTimeout != nil && *r.ReadTimeout <= 0 {
		return fmt.Errorf("gateway: route %s: ReadTimeout must be positive, is %s", key, *r.ReadTimeout)
	}
	return nil
}

// checkPrefixPath checks the path of a prefix route: it is cut off literally, so it must be a fixed subtree — starting
// with "/" (no host), without wildcards, ending with "/" and longer than "/" (nothing to cut off).
func checkPrefixPath(key, path string) error {
	switch {
	case !strings.HasPrefix(path, "/"):
		return fmt.Errorf("gateway: route %s strips its prefix (StripPrefix), but its path names a host", key)
	case strings.ContainsAny(path, "{}"):
		return fmt.Errorf("gateway: route %s strips its prefix (StripPrefix), but its path has a wildcard", key)
	case !strings.HasSuffix(path, "/"):
		return fmt.Errorf("gateway: route %s strips its prefix (StripPrefix), but its path does not end with \"/\"", key)
	case path == "/":
		return fmt.Errorf("gateway: route %s strips its prefix (StripPrefix), but its path is only \"/\"", key)
	}
	return nil
}
