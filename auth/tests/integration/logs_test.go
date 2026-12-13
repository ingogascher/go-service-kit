package integration

import (
	"bufio"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ingogascher/go-service-kit/tokencheck/tokentest"

	"github.com/ingogascher/go-service-kit/auth/tests/support"
)

// logLine is the part of a log line the checks look at.
type logLine struct {
	Event      string         `json:"event.name"`
	UserID     string         `json:"user.id"`
	Attributes map[string]any `json:"attributes"`
	raw        string
}

func logLines(t *testing.T, a *support.App) []logLine {
	t.Helper()
	var out []logLine
	scanner := bufio.NewScanner(strings.NewReader(a.Logs.String()))
	scanner.Buffer(make([]byte, 1<<20), 1<<20)
	for scanner.Scan() {
		var l logLine
		if err := json.Unmarshal(scanner.Bytes(), &l); err != nil {
			t.Fatalf("log line is not JSON: %q", scanner.Text())
		}
		l.raw = scanner.Text()
		out = append(out, l)
	}
	return out
}

// wantLine is an expected log line: event, acting user ("" none), result, target user ("" not checked), reason.
type wantLine struct {
	event, user, result, target, reason string
}

func findLine(lines []logLine, w wantLine) bool {
	for _, l := range lines {
		if l.Event != w.event || l.UserID != w.user || l.Attributes["result"] != w.result {
			continue
		}
		if w.target != "" && l.Attributes["target_user_id"] != w.target {
			continue
		}
		if w.reason != "" && l.Attributes["reason"] != w.reason {
			continue
		}
		return true
	}
	return false
}

// Log lines of the auth service name users only by ID and never carry passwords or tokens.
func TestAuthServiceLogLines(t *testing.T) {
	anna, admin := tokentest.Anna.ID, tokentest.Admin.ID
	const claraStart = "clara-start-2026"
	const annaNew = "anna-neu-geheim-2027"
	const annaReset = "anna-reset-geheim-2027"
	cases := []struct {
		name    string
		act     func(a *support.App) []*httptest.ResponseRecorder
		secrets []string
		want    []wantLine
	}{
		{"login anna succeeds", func(a *support.App) []*httptest.ResponseRecorder {
			return []*httptest.ResponseRecorder{a.Login("anna", tokentest.Anna.Secret, "")}
		}, []string{tokentest.Anna.Secret}, []wantLine{{"auth.login", anna, "success", "", ""}}},
		{"login anna with wrong password", func(a *support.App) []*httptest.ResponseRecorder {
			return []*httptest.ResponseRecorder{a.Login("anna", "falsch-falsch-falsch", "")}
		}, []string{"falsch-falsch-falsch"}, []wantLine{{"auth.login", anna, "failure", "", ""}}},
		{"login zorro", func(a *support.App) []*httptest.ResponseRecorder {
			return []*httptest.ResponseRecorder{a.Login("zorro", "zorro-geheim-2026", "")}
		}, []string{"zorro-geheim-2026"}, []wantLine{{"auth.login", "", "failure", "", "unknown_name"}}},
		{"login anna after 5 failures", func(a *support.App) []*httptest.ResponseRecorder {
			var out []*httptest.ResponseRecorder
			for range 5 {
				out = append(out, a.Login("anna", "falsch-falsch-falsch", ""))
			}
			return append(out, a.Login("anna", tokentest.Anna.Secret, ""))
		}, []string{"falsch-falsch-falsch", tokentest.Anna.Secret}, []wantLine{{"auth.login", anna, "locked", "", ""}}},
		{"logout anna", func(a *support.App) []*httptest.ResponseRecorder {
			return []*httptest.ResponseRecorder{a.Do(http.MethodPost, "/auth/logout", nil, support.StandardToken(), "")}
		}, nil, []wantLine{{"auth.logout", anna, "success", "", ""}}},
		{"anna changes her password", func(a *support.App) []*httptest.ResponseRecorder {
			return []*httptest.ResponseRecorder{a.Do(http.MethodPost, "/auth/password",
				map[string]string{"current_password": tokentest.Anna.Secret, "new_password": annaNew}, support.StandardToken(), "")}
		}, []string{tokentest.Anna.Secret, annaNew}, []wantLine{{"auth.password_changed", anna, "success", "", ""}}},
		{"admin manages users", func(a *support.App) []*httptest.ResponseRecorder {
			token := adminToken(t, a)
			return []*httptest.ResponseRecorder{
				a.Do(http.MethodPost, "/auth/users", map[string]string{"name": "clara", "role": "user", "password": claraStart}, token, ""),
				a.Do(http.MethodPost, "/auth/users/"+anna+"/role", map[string]string{"role": "guest"}, token, ""),
				a.Do(http.MethodPost, "/auth/users/"+anna+"/deactivate", nil, token, ""),
				a.Do(http.MethodPost, "/auth/users/"+anna+"/reactivate", nil, token, ""),
				a.Do(http.MethodPost, "/auth/users/"+anna+"/password", map[string]string{"password": annaReset}, token, ""),
			}
		}, []string{claraStart, annaReset}, []wantLine{
			{"auth.user_created", admin, "success", "", ""},
			{"auth.user_role_changed", admin, "success", anna, ""},
			{"auth.user_deactivated", admin, "success", anna, ""},
			{"auth.user_reactivated", admin, "success", anna, ""},
			{"auth.user_password_reset", admin, "success", anna, ""},
		}},
		{"admin creates Anna (409)", func(a *support.App) []*httptest.ResponseRecorder {
			return []*httptest.ResponseRecorder{a.Do(http.MethodPost, "/auth/users",
				map[string]string{"name": "Anna", "role": "user", "password": claraStart}, adminToken(t, a), "")}
		}, []string{claraStart}, []wantLine{{"auth.user_created", admin, "rejected", "", ""}}},
		{"refresh with standard token", func(a *support.App) []*httptest.ResponseRecorder {
			return []*httptest.ResponseRecorder{a.Refresh(support.StandardToken())}
		}, nil, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: standard users; the log of the service is captured
			a := support.Start(t)
			a.Logs.Reset()

			// when
			answers := tc.act(a)

			// then
			lines := logLines(t, a)
			for _, w := range tc.want {
				if !findLine(lines, w) {
					t.Errorf("no log line %+v in\n%s", w, a.Logs.String())
				}
			}
			for _, l := range lines {
				lower := strings.ToLower(l.raw)
				for _, name := range []string{"anna", "zorro", "clara", "gast"} {
					if strings.Contains(lower, name) {
						t.Errorf("log line names %s: %s", name, l.raw)
					}
				}
			}
			checkNoSecrets(t, a.Logs.String(), answers, tc.secrets)
		})
	}
}

// checkNoSecrets: no log line, body or header other than the cookie that sets a token carries a used password or
// an issued or sent token.
func checkNoSecrets(t *testing.T, logs string, answers []*httptest.ResponseRecorder, secrets []string) {
	t.Helper()
	exposed := []string{logs}
	for _, w := range answers {
		exposed = append(exposed, w.Body.String())
		headers := w.Header().Clone()
		headers.Del("Set-Cookie")
		for name, values := range headers {
			exposed = append(exposed, name+": "+strings.Join(values, " "))
		}
		for _, c := range w.Result().Cookies() {
			if c.Name == "access_token" && c.Value != "" {
				secrets = append(secrets, c.Value)
			} else {
				exposed = append(exposed, c.String())
			}
		}
	}
	// every token of the tests starts with the same header (EdDSA, k1): it stands for any sent or issued token
	secrets = append(secrets, strings.Split(support.StandardToken(), ".")[0]+".")
	all := strings.Join(exposed, "\n")
	for _, secret := range secrets {
		if secret != "" && strings.Contains(all, secret) {
			t.Errorf("leaked %q…", secret[:min(len(secret), 8)])
		}
	}
}
