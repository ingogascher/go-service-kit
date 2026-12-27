package gateway_test

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/ingogascher/go-service-kit/tokencheck"

	"github.com/ingogascher/go-service-kit/gateway"
	"github.com/ingogascher/go-service-kit/gateway/internal/support"
)

// twoOrigins are the additional origins of TC-001 and TC-002.
const twoOrigins = "https://Old.example,https://192.0.2.10:8443"

// loadOrigins reads the settings of a gateway at https://app.example with these additional origins.
func loadOrigins(origins string) (gateway.Config, error) {
	env := map[string]string{"PROJECT_URL": "https://app.example", "GATEWAY_ADDITIONAL_ORIGINS": origins}
	return gateway.LoadConfig(func(k string) string { return env[k] })
}

// withOrigins gives the gateway the project address https://app.example and these additional origins.
func withOrigins(t *testing.T, origins string) func(*gateway.Config) {
	t.Helper()
	loaded, err := loadOrigins(origins)
	if err != nil {
		t.Fatalf("settings: %v", err)
	}
	return func(c *gateway.Config) {
		c.ProjectURL, c.AdditionalOrigins = loaded.ProjectURL, loaded.AdditionalOrigins
	}
}

// 061 TC-001 — state-changing requests come from the project address or an additional one, exactly as entered (S-001, S-003).
func TestTC061_001_OriginOfStateChangingRequests(t *testing.T) {
	cases := []struct {
		name        string
		path        string
		origin      string // "": none
		wantReached bool
	}{
		{"project address", examplePath, "https://app.example", true},
		{"additional, entered in mixed case", examplePath, "https://old.example", true},
		{"additional with a port", examplePath, "https://192.0.2.10:8443", true},
		{"login from the additional", loginPath, "https://old.example", true},
		{"subdomain", examplePath, "https://sub.old.example", false},
		{"longer host", examplePath, "https://old.example.evil.test", false},
		{"other port", examplePath, "https://192.0.2.10", false},
		{"other scheme", examplePath, "http://old.example", false},
		{"no origin", examplePath, "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: two additional origins; the standard token in the cookie
			s := support.NewGateway(t, support.WithConfig(withOrigins(t, twoOrigins)))
			r := support.Request(http.MethodPost, tc.path, support.StandardToken, nil)
			r.Header.Del("Origin")
			if tc.origin != "" {
				r.Header.Set("Origin", tc.origin)
			}

			// when
			w := s.Do(r)

			// then
			if reached := reachedAny(s); reached != tc.wantReached {
				t.Fatalf("service reached = %v (status %d), want %v", reached, w.Code, tc.wantReached)
			}
			if !tc.wantReached && w.Code != http.StatusForbidden {
				t.Fatalf("status %d, want 403", w.Code)
			}
		})
	}
}

// 061 TC-002 — a WebSocket connection from an additional origin stands (S-002).
func TestTC061_002_UpgradeFromAdditionalOrigin(t *testing.T) {
	// given
	address, fake := upgradeGateway(t, withOrigins(t, twoOrigins))
	c := support.Dial(t, address)

	// when
	_, _ = c.Conn.Write([]byte(support.UpgradeRequest("/live/x", "https://old.example", tokenOf(tokencheck.RoleAdmin))))
	status, _ := c.Answer(answerWait)

	// then
	if status != http.StatusSwitchingProtocols || fake.Requests() != 1 {
		t.Fatalf("status %d, service reached %d times, want 101 and once", status, fake.Requests())
	}
}

// 061 TC-003 — entries separated by commas; blanks around them and empty places do not count (S-004, S-005).
func TestTC061_003_ValidAdditionalOrigins(t *testing.T) {
	cases := []struct {
		name    string
		origins string
		want    []string
	}{
		{"none", "", nil},
		{"two, a blank and a trailing comma", "https://old.example, https://192.0.2.10:8443,", []string{"https://old.example", "https://192.0.2.10:8443"}},
		{"http", "http://old.example", []string{"http://old.example"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: the entries of the case

			// when
			cfg, err := loadOrigins(tc.origins)

			// then
			var got []string
			for _, u := range cfg.AdditionalOrigins {
				got = append(got, u.String())
			}
			if err != nil || !slices.Equal(got, tc.want) {
				t.Fatalf("origins %q, error %v, want %q", got, err, tc.want)
			}
		})
	}
}

// 061 TC-004 — an entry that no browser sends as origin keeps the gateway from starting (S-005).
func TestTC061_004_InvalidAdditionalOrigins(t *testing.T) {
	for _, entry := range []string{
		"old.example", "ftp://old.example", "https://old.example/", "https://*.example", "https://user@old.example", "https://old.example:443",
		"https://old.example:", "https://old.example:0443", "https://old.example#", "https://münchen.example",
	} {
		t.Run(entry, func(t *testing.T) {
			// given: a valid entry ahead of the invalid one
			origins := "https://valid.example," + entry

			// when
			_, err := loadOrigins(origins)

			// then
			if err == nil || !strings.Contains(err.Error(), "GATEWAY_ADDITIONAL_ORIGINS") || !strings.Contains(err.Error(), `"`+entry+`"`) {
				t.Fatalf("error %v, want one naming GATEWAY_ADDITIONAL_ORIGINS and %q", err, entry)
			}
		})
	}
}
