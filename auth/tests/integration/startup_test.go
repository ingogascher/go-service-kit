package integration

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/ingogascher/go-service-kit/auth"
	"github.com/ingogascher/go-service-kit/auth/internal/shared/users"
	"github.com/ingogascher/go-service-kit/auth/tests/support"
	"github.com/ingogascher/go-service-kit/observability"
	"github.com/ingogascher/go-service-kit/tokencheck"
	"github.com/ingogascher/go-service-kit/tokencheck/tokentest"
)

// start starts the service on prepared database and environment; it returns the error of a failed start.
func start(t *testing.T, opts ...support.Option) (*support.App, error) {
	t.Helper()
	env, db, appOpts := support.Prepare(t, opts...)
	logs := &bytes.Buffer{}
	logger := observability.NewLogger(logs, observability.Service{Name: "auth-service", Version: "test", Environment: "test"})
	a, err := auth.New(context.Background(), func(k string) string { return env[k] }, logger, appOpts)
	if err != nil {
		return nil, err
	}
	t.Cleanup(a.Close)
	return &support.App{App: a, Handler: a.Handler(), DB: db, Logs: logs, Env: env}, nil
}

// firstAdminOptions start the service with or without the standard users and with the settings of the first admin
// that are not empty.
func firstAdminOptions(withUsers bool, adminName, adminSecret string) []support.Option {
	opts := []support.Option{}
	if !withUsers {
		opts = append(opts, support.WithoutUsers())
	}
	if adminName != "" {
		opts = append(opts, support.WithEnv("AUTH_INITIAL_ADMIN_NAME", adminName))
	}
	if adminSecret != "" {
		opts = append(opts, support.WithEnv("AUTH_INITIAL_ADMIN_PASSWORD", adminSecret))
	}
	return opts
}

// The first admin comes from the project environment when there is no user yet.
func TestFirstAdminFromTheEnvironment(t *testing.T) {
	const name, secret = "chefin", "chefin-geheim-2026"
	cases := []struct {
		name         string
		withUsers    bool
		adminName    string
		adminSecret  string
		wantStart    bool
		wantInMsg    []string
		wantNewAdmin bool
	}{
		{"no users, name and valid password", false, name, secret, true, nil, true},
		{"no users, both missing", false, "", "", false, []string{"AUTH_INITIAL_ADMIN_NAME", "AUTH_INITIAL_ADMIN_PASSWORD"}, false},
		{"no users, password missing", false, name, "", false, []string{"AUTH_INITIAL_ADMIN_PASSWORD"}, false},
		{"no users, password of 11 characters", false, name, "kurz-11-zei", false, []string{"too_short"}, false},
		{"no users, name with a space and valid password", false, "chef in", secret, false, []string{"invalid_name"}, false},
		{"standard users, other name and valid password", true, name, secret, true, nil, false},
		{"standard users, both missing", true, "", "", true, nil, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: the database and the settings of the case
			opts := firstAdminOptions(tc.withUsers, tc.adminName, tc.adminSecret)

			// when
			a, err := start(t, opts...)

			// then
			if !tc.wantStart {
				if err == nil {
					t.Fatal("service started")
				}
				for _, part := range tc.wantInMsg {
					if !strings.Contains(err.Error(), part) {
						t.Errorf("message %q does not name %s", err, part)
					}
				}
				return
			}
			if err != nil {
				t.Fatalf("service does not start: %v", err)
			}
			wantUsers := 4
			if tc.wantNewAdmin {
				wantUsers = 1
				stored, err := users.NewUserRepository(a.DB.DB).All(context.Background())
				if err != nil || len(stored) != 1 || stored[0].Role != tokencheck.RoleAdmin {
					t.Fatalf("stored %v (%v), want one admin", stored, err)
				}
			}
			if n := userCount(t, a); n != wantUsers {
				t.Fatalf("%d users, want %d", n, wantUsers)
			}
			if tc.adminName != "" {
				want := http.StatusUnauthorized
				if tc.wantNewAdmin {
					want = http.StatusOK
				}
				if got := a.Login(tc.adminName, tc.adminSecret, "").Code; got != want {
					t.Fatalf("login with the settings %d, want %d", got, want)
				}
			}
		})
	}
}

// jwksKeys reads the public keys of the service by key ID.
func jwksKeys(t *testing.T, a *support.App) map[string]string {
	t.Helper()
	w := a.Do(http.MethodGet, "/.well-known/jwks.json", nil, "", "")
	if w.Code != http.StatusOK {
		t.Fatalf("public keys %d", w.Code)
	}
	var set struct {
		Keys []struct {
			Kid string `json:"kid"`
			X   string `json:"x"`
		} `json:"keys"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &set); err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, k := range set.Keys {
		out[k.Kid] = k.X
	}
	return out
}

func x(k tokentest.Key) string { return base64.RawURLEncoding.EncodeToString(k.Public) }

// signingKeyCase is a case of TestSigningKeysRestartAndChange: the keys of the restart and the check afterwards (nil:
// the service does not start).
type signingKeyCase struct {
	name  string
	keys  []support.Option
	check func(t *testing.T, a *support.App, t1 string)
}

// signingKeyCases are the cases of TestSigningKeysRestartAndChange.
func signingKeyCases() []signingKeyCase {
	k1 := []support.Option{}
	k2WithK1 := []support.Option{
		support.WithEnv("AUTH_SIGNING_KEY", tokentest.K2.PKCS8Base64()), support.WithEnv("AUTH_SIGNING_KEY_ID", "k2"),
		support.WithEnv("AUTH_PREVIOUS_SIGNING_KEY", tokentest.K1.PKCS8Base64()), support.WithEnv("AUTH_PREVIOUS_SIGNING_KEY_ID", "k1"),
	}
	k2Only := []support.Option{
		support.WithEnv("AUTH_SIGNING_KEY", tokentest.K2.PKCS8Base64()), support.WithEnv("AUTH_SIGNING_KEY_ID", "k2"),
	}
	noKey := []support.Option{support.WithoutEnv("AUTH_SIGNING_KEY"), support.WithoutEnv("AUTH_SIGNING_KEY_ID")}
	return []signingKeyCase{
		{"no key", noKey, nil},
		{"current K1, refresh with T1", k1, func(t *testing.T, a *support.App, t1 string) {
			if got := a.Refresh(t1).Code; got != http.StatusOK {
				t.Fatalf("refresh %d", got)
			}
		}},
		{"current K1, public keys", k1, func(t *testing.T, a *support.App, _ string) {
			if keys := jwksKeys(t, a); len(keys) != 1 || keys["k1"] != x(tokentest.K1) {
				t.Fatalf("keys %v, want only k1", keys)
			}
		}},
		{"current K2, previous K1, login", k2WithK1, func(t *testing.T, a *support.App, _ string) {
			checkSignedWith(t, support.IssuedToken(a.Login("anna", tokentest.Anna.Secret, "")), tokentest.K2)
		}},
		{"current K2, previous K1, public keys", k2WithK1, func(t *testing.T, a *support.App, _ string) {
			if keys := jwksKeys(t, a); len(keys) != 2 || keys["k1"] != x(tokentest.K1) || keys["k2"] != x(tokentest.K2) {
				t.Fatalf("keys %v, want k1 and k2", keys)
			}
		}},
		{"current K2, previous K1, refresh with T1", k2WithK1, func(t *testing.T, a *support.App, t1 string) {
			w := a.Refresh(t1)
			if w.Code != http.StatusOK {
				t.Fatalf("refresh %d", w.Code)
			}
			checkSignedWith(t, support.IssuedToken(w), tokentest.K2)
		}},
		{"current K2, no previous, refresh with T1", k2Only, func(t *testing.T, a *support.App, t1 string) {
			if got := a.Refresh(t1).Code; got != http.StatusUnauthorized {
				t.Fatalf("refresh %d, want 401", got)
			}
		}},
		{"current K2, no previous, public keys", k2Only, func(t *testing.T, a *support.App, _ string) {
			if keys := jwksKeys(t, a); len(keys) != 1 || keys["k2"] != x(tokentest.K2) {
				t.Fatalf("keys %v, want only k2", keys)
			}
		}},
	}
}

// Signing keys: restart keeps tokens valid; a change keeps the previous key for checking.
func TestSigningKeysRestartAndChange(t *testing.T) {
	for _, tc := range signingKeyCases() {
		t.Run(tc.name, func(t *testing.T) {
			// given: standard users; T1 issued by the service with K1 at login; then a restart with the keys of the case
			first := support.Start(t)
			login := first.Login("anna", tokentest.Anna.Secret, "")
			if login.Code != http.StatusOK {
				t.Fatalf("given: login %d", login.Code)
			}
			t1 := support.IssuedToken(login)

			// when
			a, err := start(t, append([]support.Option{support.OnDatabase(first.DB)}, tc.keys...)...)

			// then
			if tc.check == nil {
				if err == nil || !strings.Contains(err.Error(), "AUTH_SIGNING_KEY") {
					t.Fatalf("error %v, want one naming AUTH_SIGNING_KEY", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("service does not start: %v", err)
			}
			tc.check(t, a, t1)
		})
	}
}

// checkSignedWith checks that the token names the key ID and carries a valid signature of the key.
func checkSignedWith(t *testing.T, token string, k tokentest.Key) {
	t.Helper()
	if kid := support.Header(t, token)["kid"]; kid != k.ID {
		t.Fatalf("key ID %v, want %s", kid, k.ID)
	}
	parts := strings.Split(token, ".")
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil || !ed25519.Verify(k.Public, []byte(parts[0]+"."+parts[1]), sig) {
		t.Fatalf("not signed with %s", k.ID)
	}
}
