package tokencheck

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

// roleName is the form of a role name: a–z, 0–9 and "_", starting with a letter.
var roleName = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

// fixedClaims are the claims of every token; an own claim of the project never has one of these names.
var fixedClaims = []string{"sub", "sid", "name", "role", "iss", "iat", "exp", "nbf", "aud", "jti"}

// FixedClaim tells whether name is a claim of every token (sub, sid, name, role and the registered ones).
func FixedClaim(name string) bool {
	for _, c := range fixedClaims {
		if c == name {
			return true
		}
	}
	return false
}

// RoleSet is the role set of the configuration: Roles, or AllRoles without.
func (c Config) RoleSet() []Role {
	if len(c.Roles) == 0 {
		return AllRoles
	}
	return c.Roles
}

// Validate checks the configuration: every role of the set is a role name (a–z, 0–9 and "_", starting with a letter)
// and none twice.
func (c Config) Validate() error {
	return CheckRoles(c.Roles)
}

// CheckRoles checks a role set: every name is a role name, none twice; the error names the name.
func CheckRoles(roles []Role) error {
	seen := make(map[Role]bool, len(roles))
	for _, r := range roles {
		if !roleName.MatchString(string(r)) {
			return fmt.Errorf("tokencheck: role %q is not a role name (a–z, 0–9, _; starting with a letter)", r)
		}
		if seen[r] {
			return fmt.Errorf("tokencheck: role %q twice in the role set", r)
		}
		seen[r] = true
	}
	return nil
}

// InSet tells whether role is one of the set.
func InSet(role Role, set []Role) bool { return hasRole(role, set) }

// Claim is the own claim of the project with the name from the verified token.
func (id Identity) Claim(name string) (any, bool) {
	v, ok := id.Claims[name]
	return v, ok
}

// ownClaims are the claims of the token payload that are not fixed: the own claims of the project. The token was
// verified before, so its payload is well-formed.
func ownClaims(raw string) map[string]any {
	parts := strings.Split(raw, ".")
	if len(parts) != 3 {
		return nil
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil
	}
	var all map[string]any
	if json.Unmarshal(payload, &all) != nil {
		return nil
	}
	own := map[string]any{}
	for k, v := range all {
		if !FixedClaim(k) {
			own[k] = v
		}
	}
	if len(own) == 0 {
		return nil
	}
	return own
}

// checkTable checks a route table of a service against the role set: every route public or with roles (not both),
// every role in the set, no pattern twice. The error names the route.
func checkTable(routes []Route, set []Role) error {
	seen := make(map[string]bool, len(routes))
	for _, route := range routes {
		switch {
		case seen[route.Pattern]:
			return fmt.Errorf("tokencheck: route %q twice in the route table", route.Pattern)
		case route.Public && len(route.Roles) > 0:
			return fmt.Errorf("tokencheck: route %q is public and names roles", route.Pattern)
		case !route.Public && len(route.Roles) == 0:
			return fmt.Errorf("tokencheck: route %q is neither public nor names roles", route.Pattern)
		}
		for _, r := range route.Roles {
			if !hasRole(r, set) {
				return fmt.Errorf("tokencheck: route %q names role %q, which is not in the role set", route.Pattern, r)
			}
		}
		seen[route.Pattern] = true
	}
	return nil
}
