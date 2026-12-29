package contract

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/ingogascher/go-service-kit/auth/events"
	"github.com/ingogascher/go-service-kit/auth/internal/shared/users"
	"github.com/ingogascher/go-service-kit/auth/tests/support"
	"github.com/ingogascher/go-service-kit/contracttest"
	"github.com/ingogascher/go-service-kit/tokencheck/tokentest"
)

// userChanged is the event of the auth service about a change of a user (contract repository).
const userChanged = "auth.user_changed.v1"

const (
	carlaName   = "carla"
	carlaSecret = "carla-geheim-2026"
)

// storedEvent is an event the service stored to publish (outbox of the messaging package).
type storedEvent struct {
	name, body, trace string
}

// eventsAfter are the stored events after the position, in order.
func eventsAfter(t *testing.T, a *support.App, position int64) []storedEvent {
	t.Helper()
	var out []storedEvent
	for _, e := range a.StoredEvents(t) {
		if e.Position > position {
			out = append(out, storedEvent{name: e.Name, body: e.Body, trace: e.Trace})
		}
	}
	return out
}

// lastPosition is the position of the last stored event (0: none).
func lastPosition(t *testing.T, a *support.App) int64 {
	t.Helper()
	events := a.StoredEvents(t)
	if len(events) == 0 {
		return 0
	}
	return events[len(events)-1].Position
}

// userID is the ID of the user with the name.
func userID(t *testing.T, a *support.App, name string) string {
	t.Helper()
	u, ok, err := users.NewUserRepository(a.DB.DB).ByName(context.Background(), name)
	if err != nil || !ok {
		t.Fatalf("user %s: stored %t (%v)", name, ok, err)
	}
	return u.ID
}

// brokerAway is the environment of a broker nobody listens at: events stay stored.
func brokerAway() []support.Option {
	return []support.Option{
		support.WithEnv("RABBITMQ_URL", "amqp://127.0.0.1:1/"),
		support.WithEnv("RABBITMQ_USER", "auth-service"),
		support.WithEnv("RABBITMQ_PASSWORD", "auth-service-geheim-2026"),
	}
}

// TC-024 — the user events of the auth service, against the schema (S-024, S-023, S-008).
func TestTC008_024_UserEventsFollowTheSchema(t *testing.T) {
	schema := contracttest.LoadEventFS(t, events.Files, userChanged)
	type want struct {
		user           string // name of the user the event is about ("" no event)
		role, status   string
		responseStatus int
	}
	admin := func(a *support.App) string {
		support.OpenSession(t, a.DB, tokentest.Admin.ID, tokentest.AdminSession, time.Now().Add(-time.Hour))
		return support.Token(tokentest.Admin, tokentest.AdminSession, 0)
	}
	create := func(a *support.App, token, name string) int {
		return a.Do(http.MethodPost, "/auth/users", map[string]string{"name": name, "role": "user", "password": carlaSecret}, token, "").Code
	}
	cases := []struct {
		name     string
		noUsers  bool
		given    func(t *testing.T, a *support.App) (token, carla string)
		act      func(a *support.App, token, carla string) int
		want     want
		firstRun bool
	}{
		{"admin creates carla as user", false,
			func(t *testing.T, a *support.App) (string, string) { return admin(a), "" },
			func(a *support.App, token, _ string) int { return create(a, token, carlaName) },
			want{carlaName, "user", "active", http.StatusCreated}, false},
		{"admin changes carla's role to guest", false,
			func(t *testing.T, a *support.App) (string, string) {
				token := admin(a)
				create(a, token, carlaName)
				return token, userID(t, a, carlaName)
			},
			func(a *support.App, token, carla string) int {
				return a.Do(http.MethodPost, "/auth/users/"+carla+"/role", map[string]string{"role": "guest"}, token, "").Code
			},
			want{carlaName, "guest", "active", http.StatusOK}, false},
		{"admin deactivates carla", false,
			func(t *testing.T, a *support.App) (string, string) {
				token := admin(a)
				create(a, token, carlaName)
				return token, userID(t, a, carlaName)
			},
			func(a *support.App, token, carla string) int {
				return a.Do(http.MethodPost, "/auth/users/"+carla+"/deactivate", nil, token, "").Code
			},
			want{carlaName, "user", "deactivated", http.StatusOK}, false},
		{"admin reactivates carla", false,
			func(t *testing.T, a *support.App) (string, string) {
				token := admin(a)
				create(a, token, carlaName)
				carla := userID(t, a, carlaName)
				a.Do(http.MethodPost, "/auth/users/"+carla+"/deactivate", nil, token, "")
				return token, carla
			},
			func(a *support.App, token, carla string) int {
				return a.Do(http.MethodPost, "/auth/users/"+carla+"/reactivate", nil, token, "").Code
			},
			want{carlaName, "user", "active", http.StatusOK}, false},
		{"first start on an empty database (first admin)", true, nil, nil,
			want{"erster-admin", "admin", "active", 0}, true},
		{"user tries to create carla (403)", false,
			func(t *testing.T, a *support.App) (string, string) { return support.StandardToken(), "" },
			func(a *support.App, token, _ string) int { return create(a, token, carlaName) },
			want{"", "", "", http.StatusForbidden}, false},
		{"name taken (409)", false,
			func(t *testing.T, a *support.App) (string, string) { return admin(a), "" },
			func(a *support.App, token, _ string) int { return create(a, token, tokentest.Anna.Name) },
			want{"", "", "", http.StatusConflict}, false},
		{"deactivate the last admin (409)", false,
			func(t *testing.T, a *support.App) (string, string) { return admin(a), "" },
			func(a *support.App, token, _ string) int {
				return a.Do(http.MethodPost, "/auth/users/"+tokentest.Admin.ID+"/deactivate", nil, token, "").Code
			},
			want{"", "", "", http.StatusConflict}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: the auth service with its users (or, on the first start, an empty database and the first admin
			// in the environment); the broker is away, so every event stays stored
			v := givenUserEventVariant(t, tc.firstRun, tc.want.user, tc.given)

			// when: the action of the variant (on the first start: the service starts)
			a, before, status := v.run(tc.act)

			// then: the answer, then exactly the expected events, each after its schema, none with carla's name or password
			if status != tc.want.responseStatus {
				t.Fatalf("status %d, want %d", status, tc.want.responseStatus)
			}
			events := eventsAfter(t, a, before)
			for _, e := range events {
				if e.name != userChanged {
					t.Errorf("event %q, want only %s", e.name, userChanged)
				}
				if err := schema.Valid([]byte(e.body)); err != nil {
					t.Errorf("event %s does not follow its schema: %v\n%s", e.name, err, e.body)
				}
				for _, secret := range []string{carlaName, carlaSecret} {
					if strings.Contains(e.name+e.body+e.trace, secret) {
						t.Errorf("event holds %q: %s %s", secret, e.body, e.trace)
					}
				}
			}
			if tc.want.user == "" {
				if len(events) != 0 {
					t.Errorf("%d events, want none: %v", len(events), events)
				}
				return
			}
			if len(events) != 1 {
				t.Fatalf("%d events, want exactly one: %v", len(events), events)
			}
			var body map[string]any
			if err := json.Unmarshal([]byte(events[0].body), &body); err != nil {
				t.Fatalf("event body: %v", err)
			}
			if id := userID(t, a, tc.want.user); body["user_id"] != id || body["role"] != tc.want.role || body["status"] != tc.want.status {
				t.Errorf("event %s, want user_id %s, role %s, status %s", events[0].body, id, tc.want.role, tc.want.status)
			}
		})
	}
}

// 052 TC-004 — the event also carries occurred_at, the same moment as changed_at (S-007).
func TestTC052_004_UserEventCarriesOccurredAt(t *testing.T) {
	// given: the auth service with a signed-in admin; the broker is away, so the event stays stored
	schema := contracttest.LoadEventFS(t, events.Files, userChanged)
	v := givenUserEventVariant(t, false, carlaName, func(_ *testing.T, a *support.App) (string, string) {
		support.OpenSession(t, a.DB, tokentest.Admin.ID, tokentest.AdminSession, time.Now().Add(-time.Hour))
		return support.Token(tokentest.Admin, tokentest.AdminSession, 0), ""
	})

	// when: the admin creates a user
	a, before, _ := v.run(func(a *support.App, token, _ string) int {
		return a.Do(http.MethodPost, "/auth/users", map[string]string{"name": carlaName, "role": "user", "password": carlaSecret}, token, "").Code
	})

	// then
	stored := eventsAfter(t, a, before)
	if len(stored) != 1 {
		t.Fatalf("%d events, want one", len(stored))
	}
	var body map[string]any
	if err := json.Unmarshal([]byte(stored[0].body), &body); err != nil {
		t.Fatal(err)
	}
	if err := schema.Valid([]byte(stored[0].body)); err != nil || body["occurred_at"] == nil || body["occurred_at"] != body["changed_at"] {
		t.Errorf("event %s (%v), want a valid one with occurred_at equal to changed_at", stored[0].body, err)
	}
}

// userEventVariant is the given of a TC-024 variant: the started service with its token and carla, or, on the first
// start, the options to start it with.
type userEventVariant struct {
	t        *testing.T
	firstRun bool
	opts     []support.Option
	a        *support.App
	token    string
	carla    string
}

// givenUserEventVariant prepares a TC-024 variant with the broker away: on the first start an empty database and the
// first admin named admin in the environment, otherwise the started service after the given of the variant.
func givenUserEventVariant(t *testing.T, firstRun bool, admin string,
	given func(t *testing.T, a *support.App) (token, carla string),
) userEventVariant {
	t.Helper()
	v := userEventVariant{t: t, firstRun: firstRun, opts: brokerAway()}
	if firstRun {
		v.opts = append(v.opts, support.WithoutUsers(), support.WithEnv("AUTH_INITIAL_ADMIN_NAME", admin),
			support.WithEnv("AUTH_INITIAL_ADMIN_PASSWORD", "erster-admin-geheim-2026"))
		return v
	}
	v.a = support.Start(t, v.opts...)
	v.token, v.carla = given(t, v.a)
	return v
}

// run is the action of the variant (on the first start: the service starts); it returns the service, the outbox
// position before the action and the answer.
func (v userEventVariant) run(act func(a *support.App, token, carla string) int) (*support.App, int64, int) {
	v.t.Helper()
	if v.firstRun {
		return support.Start(v.t, v.opts...), 0, 0
	}
	before := lastPosition(v.t, v.a)
	return v.a, before, act(v.a, v.token, v.carla)
}
