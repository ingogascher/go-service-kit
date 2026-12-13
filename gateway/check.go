package gateway

// Validate checks the configuration: the role set (role names, none twice), a project address and positive limits.
// The error names the setting.
func (c Config) Validate() error {
	return nil // TODO 012 Phase 4 (S-023, S-029)
}

// check checks the configuration and the route table: no route twice (method and path), every upstream with a valid
// address. The error names the route or the upstream service.
func check(cfg Config, routes []Route) error {
	return cfg.Validate() // TODO 012 Phase 4 (S-018, S-019)
}
