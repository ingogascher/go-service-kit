package integration

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ingogascher/go-service-kit/tokencheck/tokentest"

	"github.com/ingogascher/go-service-kit/auth"
	"github.com/ingogascher/go-service-kit/auth/tests/support"
)

// userEvent is the part of a user event in the outbox the checks look at.
type userEvent struct {
	UserID string `json:"user_id"`
	Role   string `json:"role"`
	Status string `json:"status"`
}

// userEvents are the user events in the outbox, in their order.
func userEvents(t *testing.T, a *support.App) []userEvent {
	t.Helper()
	rows, err := a.Pool.Query(context.Background(), "SELECT body FROM event_outbox WHERE name = 'auth.user_changed.v1' ORDER BY position")
	if err != nil {
		t.Fatal(err)
	}
	events, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (userEvent, error) {
		var body []byte
		var e userEvent
		if err := r.Scan(&body); err != nil {
			return e, err
		}
		return e, json.Unmarshal(body, &e)
	})
	if err != nil {
		t.Fatal(err)
	}
	return events
}

// managementLines are the log lines about the user management (auth.user_*), as "event result".
func managementLines(t *testing.T, a *support.App) []string {
	t.Helper()
	var out []string
	for _, l := range logLines(t, a) {
		if strings.HasPrefix(l.Event, "auth.user_") {
			out = append(out, l.Event+" "+l.Attributes["result"].(string))
		}
	}
	return out
}

// withRecordingHook: the hook of the test project, which writes every call into its table.
func withRecordingHook() support.Option {
	return testProject(func(p auth.Options, o *auth.Options) { o.OnUserChange, o.Migrations = p.OnUserChange, p.Migrations })
}

// unchangedCase is a case of TestTC015_005: the action of admin and what follows from it.
type unchangedCase struct {
	name     string
	path     string
	body     any
	wantUser map[string]any // answer body: name, role, active; nil not checked
	wantEvts []userEvent
	wantHook []support.HookCall
	wantLogs []string
	then     func(t *testing.T, a *support.App, annaTokens []string)
}

func unchangedCases() []unchangedCase {
	anna, bernd, admin := tokentest.Anna.ID, tokentest.Bernd.ID, tokentest.Admin.ID
	return []unchangedCase{
		{"anna's role to user (she has it)", "/auth/users/" + anna + "/role", map[string]string{"role": "user"},
			map[string]any{"name": "anna", "role": "user", "active": true}, nil, nil, nil, nil},
		{"deactivate bernd (he is)", "/auth/users/" + bernd + "/deactivate", nil,
			map[string]any{"name": "bernd", "role": "user", "active": false}, nil, nil, nil, nil},
		{"reactivate anna (she is active)", "/auth/users/" + anna + "/reactivate", nil,
			map[string]any{"name": "anna", "role": "user", "active": true}, nil, nil, nil, nil},
		{"own role to admin (only active admin)", "/auth/users/" + admin + "/role", map[string]string{"role": "admin"},
			map[string]any{"name": "admin", "role": "admin", "active": true}, nil, nil, nil, nil},
		{"anna's role to guest", "/auth/users/" + anna + "/role", map[string]string{"role": "guest"},
			map[string]any{"name": "anna", "role": "guest", "active": true},
			[]userEvent{{UserID: anna, Role: "guest", Status: "active"}},
			[]support.HookCall{{UserID: anna, Kind: auth.ChangeRole, Role: "guest", Status: "active"}},
			[]string{"auth.user_role_changed success"}, nil},
		{"reset anna's password to her current one", "/auth/users/" + anna + "/password", map[string]string{"password": tokentest.Anna.Secret},
			nil, nil, nil, []string{"auth.user_password_reset success"}, noSessionOfAnnaRenews},
	}
}

// noSessionOfAnnaRenews: neither of anna's sessions renews.
func noSessionOfAnnaRenews(t *testing.T, a *support.App, annaTokens []string) {
	t.Helper()
	for i, token := range annaTokens {
		if got := a.Refresh(token).Code; got != http.StatusUnauthorized {
			t.Errorf("refresh with anna's session %d: %d, want 401", i+1, got)
		}
	}
}

// 015 TC-005 — a call without change answers 200 without event, hook call and log line (S-010 to S-016).
func TestTC015_005_CallWithoutChange(t *testing.T) {
	for _, tc := range unchangedCases() {
		t.Run(tc.name, func(t *testing.T) {
			// given: standard users; anna has two open sessions; the hook records every call; outbox and log lines empty
			a := support.Start(t, withRecordingHook())
			support.OpenSession(t, a.Pool, tokentest.Anna.ID, tokentest.AnnaSession2, time.Now().Add(-time.Hour))
			annaTokens := []string{support.StandardToken(), support.Token(tokentest.Anna, tokentest.AnnaSession2, 0)}
			token := adminToken(t, a)

			// when
			w := a.Do(http.MethodPost, tc.path, tc.body, token, "")

			// then
			if w.Code != http.StatusOK {
				t.Fatalf("status %d, want 200 (body %s)", w.Code, w.Body.String())
			}
			if tc.wantUser != nil {
				body := support.Body(t, w)
				for k, v := range tc.wantUser {
					if body[k] != v {
						t.Errorf("answer %s: %s = %v, want %v", w.Body.String(), k, body[k], v)
					}
				}
			}
			if got := userEvents(t, a); !slices.Equal(got, tc.wantEvts) {
				t.Errorf("user events %v, want %v", got, tc.wantEvts)
			}
			if got := support.HookCalls(t, a.Pool); !slices.Equal(got, tc.wantHook) {
				t.Errorf("hook calls %v, want %v", got, tc.wantHook)
			}
			if got := managementLines(t, a); !slices.Equal(got, tc.wantLogs) {
				t.Errorf("log lines %v, want %v", got, tc.wantLogs)
			}
			if tc.then != nil {
				tc.then(t, a, annaTokens)
			}
		})
	}
}

// heldHookOption: the hook of the test project records every call and holds its first call until another
// transaction waits for a lock (the second request waits for the lock of the same user), then lets it go on.
func heldHookOption(t *testing.T) support.Option {
	var calls atomic.Int32
	hook := func(ctx context.Context, d auth.DB, c auth.UserChange) error {
		if err := support.RecordHookCall(ctx, d, c); err != nil {
			return err
		}
		if calls.Add(1) == 1 {
			waitForLockWaiter(ctx, t, d)
		}
		return nil
	}
	return testProject(func(p auth.Options, o *auth.Options) { o.OnUserChange, o.Migrations = hook, p.Migrations })
}

// waitForLockWaiter polls the database until a transaction waits for a lock (at most 10 s).
func waitForLockWaiter(ctx context.Context, t *testing.T, d auth.DB) {
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		var waiting int
		if err := d.QueryRow(ctx, "SELECT count(*) FROM pg_locks WHERE NOT granted").Scan(&waiting); err != nil {
			t.Errorf("lock wait: %v", err)
			return
		}
		if waiting > 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Error("given: the second request never waited for the lock of the user")
}

// 015 TC-006 — of two equal calls at the same time, exactly one triggers event, hook and log line (S-016).
func TestTC015_006_TwoEqualCallsAtTheSameTime(t *testing.T) {
	cases := []struct {
		name     string
		path     string
		body     any
		wantUser map[string]any
		wantLog  string
	}{
		{"deactivate anna twice", "/auth/users/" + tokentest.Anna.ID + "/deactivate", nil,
			map[string]any{"name": "anna", "role": "user", "active": false}, "auth.user_deactivated success"},
		{"anna's role to guest twice", "/auth/users/" + tokentest.Anna.ID + "/role", map[string]string{"role": "guest"},
			map[string]any{"name": "anna", "role": "guest", "active": true}, "auth.user_role_changed success"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: standard users; the hook holds its first call until the second request waits for the lock
			a := support.Start(t, heldHookOption(t))
			token := adminToken(t, a)

			// when: admin sends both requests at the same time
			answers := make([]*httptest.ResponseRecorder, 2)
			var wg sync.WaitGroup
			for i := range answers {
				wg.Go(func() { answers[i] = a.Do(http.MethodPost, tc.path, tc.body, token, "") })
			}
			wg.Wait()

			// then
			for i, w := range answers {
				if w.Code != http.StatusOK {
					t.Fatalf("answer %d: %d, want 200", i+1, w.Code)
				}
				body := support.Body(t, w)
				for k, v := range tc.wantUser {
					if body[k] != v {
						t.Errorf("answer %d %s: %s = %v, want %v", i+1, w.Body.String(), k, body[k], v)
					}
				}
			}
			if n := len(userEvents(t, a)); n != 1 {
				t.Errorf("%d user events, want 1", n)
			}
			if n := len(support.HookCalls(t, a.Pool)); n != 1 {
				t.Errorf("%d hook calls, want 1", n)
			}
			if got := managementLines(t, a); !slices.Equal(got, []string{tc.wantLog}) {
				t.Errorf("log lines %v, want [%s]", got, tc.wantLog)
			}
		})
	}
}
