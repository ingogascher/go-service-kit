package unit

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ingogascher/go-service-kit/gateway"
	"github.com/ingogascher/go-service-kit/jsonhttp"
	"github.com/ingogascher/go-service-kit/tokencheck"

	"github.com/ingogascher/go-service-kit/auth"
	"github.com/ingogascher/go-service-kit/auth/internal/shared/passwords"
	"github.com/ingogascher/go-service-kit/auth/tests/support"
)

// roles is a role set from names.
func roles(names ...string) []tokencheck.Role {
	out := make([]tokencheck.Role, len(names))
	for i, n := range names {
		out[i] = tokencheck.Role(n)
	}
	return out
}

// validGatewayConfig is a valid configuration of a gateway from the environment.
func validGatewayConfig(t *testing.T) gateway.Config {
	t.Helper()
	cfg, err := gateway.LoadConfig(func(k string) string {
		return map[string]string{"PROJECT_URL": "http://localhost:8080"}[k]
	})
	if err != nil {
		t.Fatalf("given: %v", err)
	}
	return cfg
}

// 012 TC-015 — role set: default and refusal at the start (S-023, S-014).
func TestTC012_015_RoleSetDefaultAndRefusal(t *testing.T) {
	cases := []struct {
		name      string
		component string // auth, gateway, service
		roles     []tokencheck.Role
		wantErr   string // "" valid
		wantSet   []tokencheck.Role
	}{
		{"auth, not given", "auth", nil, "", roles("admin", "user", "guest")},
		{"auth, admin user editor", "auth", roles("admin", "user", "editor"), "", roles("admin", "user", "editor")},
		{"auth without admin", "auth", roles("user", "editor"), "admin", nil},
		{"gateway with Editor", "gateway", roles("admin", "Editor"), "Editor", nil},
		{"service with 1x", "service", roles("admin", "1x"), "1x", nil},
		{"auth with user twice", "auth", roles("admin", "user", "user"), "user", nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: the configuration of the component with the role set of the case
			var check func() error
			var set func() []tokencheck.Role
			switch tc.component {
			case "auth":
				o := auth.Options{Roles: tc.roles}
				check, set = o.Validate, o.RoleSet
			case "gateway":
				cfg := validGatewayConfig(t)
				cfg.Roles = tc.roles
				check, set = cfg.Validate, func() []tokencheck.Role { return tc.roles }
			case "service":
				cfg := tokencheck.Config{Issuer: "auth-service", Roles: tc.roles}
				v := tokencheck.NewVerifier(nil, cfg)
				check = func() error { return tokencheck.Register(jsonhttp.NewServeMux(), v, nil) }
				set = cfg.RoleSet
			}

			// when: the configuration is checked
			err := check()

			// then
			if tc.wantErr == "" {
				if err != nil || !slices.Equal(set(), tc.wantSet) {
					t.Fatalf("error %v, set %v; want valid with %v", err, set(), tc.wantSet)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("error %v, want one naming %s", err, tc.wantErr)
			}
		})
	}
}

// 012 TC-019 — own password rule (S-028).
func TestTC012_019_OwnPasswordRule(t *testing.T) {
	invalidReason := func(name, password string) string { // the digit rule with a reason outside the contract
		if support.NeedsDigit(name, password) != "" {
			return "Needs Digit!"
		}
		return ""
	}
	cases := []struct {
		name       string
		rule       passwords.Rule
		password   string
		wantReason string // "" valid
	}{
		{"no rule", nil, "ohneziffernlang", ""},
		{"digit rule, no digit", support.NeedsDigit, "ohneziffernlang", "needs_digit"},
		{"digit rule, digit", support.NeedsDigit, "mit1ziffernlang", ""},
		{"digit rule, violates both", support.NeedsDigit, "kurz", "too_short"},
		{"digit rule with an invalid reason", invalidReason, "ohneziffernlang", "password_rule"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: user name anna; the own password rule of the case

			// when: the password is checked
			err := passwords.Check(tc.rule, "anna", tc.password)

			// then
			var rule *passwords.RuleError
			switch {
			case tc.wantReason == "" && err != nil:
				t.Fatalf("violated: %v", err)
			case tc.wantReason != "" && (!errors.As(err, &rule) || rule.Reason != tc.wantReason):
				t.Fatalf("error %v, want reason %s", err, tc.wantReason)
			}
		})
	}
}

// 012 TC-021 — lifetimes: defaults and invalid values (S-029).
func TestTC012_021_LifetimesDefaultsAndInvalidValues(t *testing.T) {
	type lifetimes struct{ token, idle, maxAge time.Duration }
	cases := []struct {
		name      string
		component string
		code      auth.Lifetimes    // the lifetimes set in code (auth.Options, gateway.Project)
		env       map[string]string // the settings of the environment (a 0 in code means "not given")
		idle      time.Duration     // gateway: the idle timeout of its configuration (0: from the project)
		want      lifetimes
		wantErr   string
	}{
		{"auth, none", "auth", auth.Lifetimes{}, nil, 0, lifetimes{30 * time.Minute, 60 * time.Minute, 7 * 24 * time.Hour}, ""},
		{"auth, token 15 min", "auth", auth.Lifetimes{TokenTTL: 15 * time.Minute}, nil, 0, lifetimes{15 * time.Minute, 60 * time.Minute, 7 * 24 * time.Hour}, ""},
		{"auth, maximum age 0", "auth", auth.Lifetimes{}, map[string]string{"AUTH_SESSION_MAX_AGE": "0s"}, 0, lifetimes{}, "AUTH_SESSION_MAX_AGE"},
		{"gateway, idle -1 min", "gateway", auth.Lifetimes{}, nil, -time.Minute, lifetimes{}, "IdleTimeout"},
		{"gateway, idle 240 min in code, 60 min in the environment", "gateway", auth.Lifetimes{IdleTimeout: 240 * time.Minute}, map[string]string{"AUTH_IDLE_TIMEOUT": "60m"}, 0, lifetimes{idle: 240 * time.Minute}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: the configuration of the component with the values of the case
			env := support.BaseEnv()
			for _, k := range []string{"AUTH_TOKEN_TTL", "AUTH_IDLE_TIMEOUT", "AUTH_SESSION_MAX_AGE"} {
				delete(env, k)
			}
			env["DATABASE_URL"] = "postgresql://test@localhost/test"
			for k, v := range tc.env {
				env[k] = v
			}
			gw := validGatewayConfig(t)
			gw.IdleTimeout = tc.idle

			// when: the configuration is checked
			var got lifetimes
			var err error
			if tc.component == "auth" {
				var l auth.Lifetimes
				l, err = auth.Options{Lifetimes: tc.code}.SessionLifetimes(func(k string) string { return env[k] })
				got = lifetimes{l.TokenTTL, l.IdleTimeout, l.SessionMaxAge}
			} else if tc.idle == 0 {
				var cfg gateway.Config
				env["PROJECT_URL"] = "http://localhost:8080"
				cfg, err = gateway.Project{Lifetimes: tc.code}.Config(func(k string) string { return env[k] })
				got = lifetimes{idle: cfg.IdleTimeout}
			} else {
				err = gw.Validate()
			}

			// then
			if tc.wantErr == "" {
				if err != nil || got != tc.want {
					t.Fatalf("error %v, lifetimes %v; want %v", err, got, tc.want)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("error %v, want one naming %s", err, tc.wantErr)
			}
		})
	}
}

// 012 TC-023 — an own claim with a fixed name (S-030).
func TestTC012_023_OwnClaimWithAFixedName(t *testing.T) {
	// given: the options of the auth service with the own claim role
	o := auth.Options{Claims: auth.Claims{Names: []string{"role"}}}

	// when: the options are checked
	err := o.Validate()

	// then
	if err == nil || !strings.Contains(err.Error(), "role") {
		t.Fatalf("error %v, want one naming role", err)
	}
}
