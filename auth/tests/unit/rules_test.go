package unit

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ingogascher/go-service-kit/clientaddr"
	"github.com/ingogascher/go-service-kit/tokencheck"
	"github.com/ingogascher/go-service-kit/tokencheck/tokentest"

	"github.com/ingogascher/go-service-kit/auth/internal/shared/passwords"
	"github.com/ingogascher/go-service-kit/auth/internal/shared/throttle"
	"github.com/ingogascher/go-service-kit/auth/internal/shared/tokens"
	"github.com/ingogascher/go-service-kit/auth/internal/shared/users"
)

func segment(t *testing.T, raw string) map[string]any {
	t.Helper()
	b, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// An issued token is signed with EdDSA and the key ID and carries every claim; it lives as long as set.
func TestIssuedToken(t *testing.T) {
	cases := []struct {
		name    string
		role    tokencheck.Role
		ttl     time.Duration
		wantExp time.Duration
	}{
		{"user, default lifetime", tokencheck.RoleUser, 30 * time.Minute, 30 * time.Minute},
		{"admin, 10 min", tokencheck.RoleAdmin, 10 * time.Minute, 10 * time.Minute},
		{"guest, default lifetime", tokencheck.RoleGuest, 30 * time.Minute, 30 * time.Minute},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: current key K1, the issuer; anna with the role of the case; a new session; the lifetime
			key := tokens.Key{ID: tokentest.K1.ID, Private: tokentest.K1.Private}
			issuer := tokens.NewIssuer(key, tokentest.Issuer, tc.ttl, func() time.Time { return tokentest.Now })

			// when
			token, _, err := issuer.Issue(tokens.Subject{UserID: tokentest.Anna.ID, Name: "anna", Role: tc.role}, tokentest.AnnaSession)

			// then
			if err != nil {
				t.Fatal(err)
			}
			parts := strings.Split(token, ".")
			if len(parts) != 3 {
				t.Fatalf("not a token: %q", token)
			}
			header, claims := segment(t, parts[0]), segment(t, parts[1])
			if header["alg"] != "EdDSA" || header["kid"] != "k1" {
				t.Fatalf("header %v", header)
			}
			sig, err := base64.RawURLEncoding.DecodeString(parts[2])
			if err != nil || !ed25519.Verify(tokentest.K1.Public, []byte(parts[0]+"."+parts[1]), sig) {
				t.Fatal("signature not valid with K1")
			}
			want := map[string]any{
				"sub": tokentest.Anna.ID, "sid": tokentest.AnnaSession, "name": "anna", "role": string(tc.role),
				"iss": tokentest.Issuer, "iat": float64(tokentest.Now.Unix()), "exp": float64(tokentest.Now.Add(tc.wantExp).Unix()),
			}
			for k, v := range want {
				if claims[k] != v {
					t.Errorf("claim %s = %v, want %v", k, claims[k], v)
				}
			}
		})
	}
}

// attempt is one login of the history before the checked one: name, address, success.
type attempt struct {
	name, addr string
	ok         bool
}

func failures(n int, name, addr string) []attempt {
	out := make([]attempt, n)
	for i := range out {
		out[i] = attempt{name: name, addr: addr}
	}
	return out
}

func distinctFailures(n int, addr string) []attempt {
	out := make([]attempt, n)
	for i := range out {
		out[i] = attempt{name: "name" + string(rune('a'+i%26)) + string(rune('a'+i/26)), addr: addr}
	}
	return out
}

func concat(parts ...[]attempt) []attempt {
	var out []attempt
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

// The login brake: per name and address, per address, within the window.
func TestLoginBrake(t *testing.T) {
	cases := []struct {
		name     string
		perName  int
		before   []attempt
		after    time.Duration // time of the checked login after the first failure
		login    attempt
		wantOpen bool
	}{
		{"4 failures", 0, failures(4, "anna", "A"), 0, attempt{name: "anna", addr: "A"}, true},
		{"5 failures, 14 min later", 0, failures(5, "anna", "A"), 14 * time.Minute, attempt{name: "anna", addr: "A"}, false},
		{"5 failures, 15 min + 1 s later", 0, failures(5, "anna", "A"), 15*time.Minute + time.Second, attempt{name: "anna", addr: "A"}, true},
		{"4 failures, success, 4 failures", 0, concat(failures(4, "anna", "A"), []attempt{{name: "anna", addr: "A", ok: true}}, failures(4, "anna", "A")), 0, attempt{name: "anna", addr: "A"}, true},
		{"success does not reset the address", 0, concat(distinctFailures(19, "A"), []attempt{{name: "anna", addr: "A", ok: true}}, failures(1, "zorro", "A")), 0, attempt{name: "gast", addr: "A"}, false},
		{"other case counts as the same name", 0, failures(5, "Anna", "A"), 0, attempt{name: "anna", addr: "A"}, false},
		{"same name, other address", 0, failures(5, "anna", "A"), 0, attempt{name: "anna", addr: "B"}, true},
		{"19 failures from the address", 0, distinctFailures(19, "A"), 0, attempt{name: "gast", addr: "A"}, true},
		{"20 failures from the address", 0, distinctFailures(20, "A"), 0, attempt{name: "gast", addr: "A"}, false},
		{"limit per name set to 3", 3, failures(3, "anna", "A"), 0, attempt{name: "anna", addr: "A"}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: the history of the case; limits 5 per name and address, 20 per address, 15 min unless set
			clock := tokentest.NewClock()
			limits := throttle.Limits{PerName: 5, PerAddress: 20, Window: 15 * time.Minute}
			if tc.perName != 0 {
				limits.PerName = tc.perName
			}
			l := throttle.New(limits, clock.Now)
			for _, a := range tc.before {
				if a.ok {
					l.Success(a.name, a.addr)
				} else {
					l.Failure(a.name, a.addr)
				}
			}
			clock.Advance(tc.after)

			// when
			open := l.Allowed(tc.login.name, tc.login.addr)

			// then
			if open != tc.wantOpen {
				t.Fatalf("allowed = %v, want %v", open, tc.wantOpen)
			}
		})
	}
}

// The client address counts from X-Forwarded-For only for a registered proxy, also one registered by name.
func TestClientAddressInAuthService(t *testing.T) {
	cases := []struct {
		name      string
		proxies   []string
		resolves  []string // what "gateway" resolves to at each request
		senders   []string
		forwarded string
		want      string
	}{
		{"no proxy", nil, nil, []string{"10.0.0.3"}, "198.51.100.7", "10.0.0.3"},
		{"from proxy", []string{"10.0.0.3"}, nil, []string{"10.0.0.3"}, "198.51.100.7", "198.51.100.7"},
		{"from proxy, two addresses", []string{"10.0.0.3"}, nil, []string{"10.0.0.3"}, "192.0.2.1, 198.51.100.7", "198.51.100.7"},
		{"not from proxy", []string{"10.0.0.3"}, nil, []string{"203.0.113.5"}, "198.51.100.7", "203.0.113.5"},
		{"from proxy, no header", []string{"10.0.0.3"}, nil, []string{"10.0.0.3"}, "", "10.0.0.3"},
		{"proxy by name", []string{"gateway"}, []string{"10.0.0.3"}, []string{"10.0.0.3"}, "198.51.100.7", "198.51.100.7"},
		{"proxy by name, new address after restart", []string{"gateway"}, []string{"10.0.0.3", "10.0.0.4"}, []string{"10.0.0.3", "10.0.0.4"}, "198.51.100.7", "198.51.100.7"},
		{"proxy by name, other sender", []string{"gateway"}, []string{"10.0.0.3"}, []string{"10.0.0.5"}, "198.51.100.7", "10.0.0.5"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: the registered proxies; the name resolves through a fake as the case says, per request
			lookups := 0
			r := clientaddr.Resolver{TrustedProxies: tc.proxies, LookupHost: func(_ context.Context, host string) ([]string, error) {
				if host != "gateway" || len(tc.resolves) == 0 {
					return nil, errors.New("unknown host")
				}
				addr := tc.resolves[min(lookups, len(tc.resolves)-1)]
				lookups++
				return []string{addr}, nil
			}}
			for i, sender := range tc.senders {
				req := httptest.NewRequest(http.MethodPost, "/auth/login", nil)
				req.RemoteAddr = sender + ":40000"
				if tc.forwarded != "" {
					req.Header.Set("X-Forwarded-For", tc.forwarded)
				}
				lookups = i

				// when
				got := r.ClientAddress(req)

				// then
				if got != tc.want {
					t.Fatalf("request %d: client address %q, want %q", i+1, got, tc.want)
				}
			}
		})
	}
}

// The password rules: 12 to 128 characters, not equal to the user name regardless of case.
func TestPasswordRules(t *testing.T) {
	cases := []struct {
		name       string
		password   string
		wantReason string // "" valid
	}{
		{"empty", "", "too_short"},
		{"11 characters", strings.Repeat("a", 11), "too_short"},
		{"12 lower-case letters", strings.Repeat("a", 12), ""},
		{"12 times ä (24 bytes)", strings.Repeat("ä", 12), ""},
		{"128 times ä", strings.Repeat("ä", 128), ""},
		{"129 characters", strings.Repeat("a", 129), "too_long"},
		{"equal to the user name", "annaschmidt12", "equals_name"},
		{"equal to the user name, other case", "AnnaSchmidt12", "equals_name"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: the user name annaschmidt12
			const name = "annaschmidt12"

			// when
			err := passwords.CheckRules(name, tc.password)

			// then
			var rule *passwords.RuleError
			switch {
			case tc.wantReason == "" && err != nil:
				t.Fatalf("want valid, got %v", err)
			case tc.wantReason != "" && (!errors.As(err, &rule) || rule.Reason != tc.wantReason):
				t.Fatalf("want %s, got %v", tc.wantReason, err)
			}
		})
	}
}

// The rule for user names: 1 to 64 characters from a-z, A-Z, 0-9 and . _ - @ +.
func TestUserNameRule(t *testing.T) {
	cases := []struct {
		name      string
		userName  string
		wantValid bool
	}{
		{"1 character", "a", true},
		{"64 characters", strings.Repeat("a", 64), true},
		{"mail address", "anna.mueller@example.org", true},
		{"underscore, hyphen, digit, plus", "Anna_B-2+x", true},
		{"empty", "", false},
		{"65 characters", strings.Repeat("a", 65), false},
		{"space", "qa anna", false},
		{"line break", "qa\nzeile", false},
		{"NUL", "qa\u0000x", false},
		{"bidi character", "sec-\u202eevil", false},
		{"umlaut", "jürgen", false},
		{"cyrillic e", "ch\u0435fin", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: the name of the case

			// when
			err := users.CheckName(tc.userName)

			// then
			if valid := err == nil; valid != tc.wantValid {
				t.Fatalf("valid = %v (%v), want %v", valid, err, tc.wantValid)
			}
		})
	}
}
