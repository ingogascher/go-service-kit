package tokencheck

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
	return nil // TODO 012 Phase 4 (S-023)
}

// Claim is the own claim of the project with the name from the verified token.
func (id Identity) Claim(name string) (any, bool) {
	return nil, false // TODO 012 Phase 4 (S-032)
}
