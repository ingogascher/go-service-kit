//go:build integration

package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"

	"github.com/ingogascher/go-service-kit/auth/tests/support"
	"github.com/ingogascher/go-service-kit/messaging/messagingtest"
	"github.com/ingogascher/go-service-kit/rabbitmqsetup"
	"github.com/ingogascher/go-service-kit/tokencheck"
)

const (
	userChanged = "auth.user_changed.v1"
	publisher   = "auth-service"
	consumer    = "konto"
	waitEvent   = 20 * time.Second
)

// templateRegistry is the event registry of a project with the user event (publisher the auth service, one consumer),
// with the publisher of the user event replaced if one is given.
func templateRegistry(t *testing.T, publisherOfUserEvent string) rabbitmqsetup.Registry {
	t.Helper()
	reg, err := rabbitmqsetup.ParseRegistry([]byte("events:\n  " + userChanged + ":\n    publisher: " + publisher + "\n    consumers: [" + consumer + "]\n"))
	if err != nil {
		t.Fatalf("given: registry: %v", err)
	}
	if publisherOfUserEvent != "" {
		e := reg.Events[userChanged]
		e.Publisher = publisherOfUserEvent
		reg.Events[userChanged] = e
	}
	return reg
}

// brokerEnv is the environment of the auth service against the address (broker or proxy), with the short retry
// interval of the documented setting RABBITMQ_RETRY_INTERVAL.
func brokerEnv(b messagingtest.Broker, address string) []support.Option {
	if address == "" {
		address = b.URL
	}
	return []support.Option{
		support.WithEnv("RABBITMQ_URL", address),
		support.WithEnv("RABBITMQ_USER", publisher),
		support.WithEnv("RABBITMQ_PASSWORD", messagingtest.Password(publisher)),
		support.WithEnv("RABBITMQ_RETRY_INTERVAL", messagingtest.RetryInterval.String()),
	}
}

// createInSpan sends "admin creates the user" in a request that carries the active span of ctx.
func createInSpan(ctx context.Context, a *support.App, token, name string) *httptest.ResponseRecorder {
	body, _ := json.Marshal(map[string]string{"name": name, "role": "user", "password": name + "-geheim-2026"})
	r := httptest.NewRequestWithContext(ctx, http.MethodPost, "/auth/users", bytes.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	otel.GetTextMapPropagator().Inject(ctx, propagation.HeaderCarrier(r.Header))
	tokencheck.SetBearer(r, token)
	r.RemoteAddr = support.DefaultClient + ":50000"
	w := httptest.NewRecorder()
	a.Handler.ServeHTTP(w, r)
	return w
}

// about are the deliveries of user events about the user.
func about(rec *messagingtest.Recorder, userID string) []messagingtest.Received {
	var out []messagingtest.Received
	for _, c := range rec.Calls() {
		var body struct {
			UserID string `json:"user_id"`
		}
		if json.Unmarshal(c.Delivery.Body, &body) == nil && body.UserID == userID {
			out = append(out, c)
		}
	}
	return out
}

// TC-008 — the event of a database change arrives at least once (S-008, S-009, S-010, S-021).
func TestTC008_008_EventOfAChangeArrivesAtLeastOnce(t *testing.T) {
	b := messagingtest.FromEnv(t)
	cases := []struct {
		name string
		// before prepares the service before the request; it returns the service that handles it
		before func(t *testing.T, proxy *messagingtest.Proxy) *support.App
		// after does what follows the request (reconnect, restart, corrected setup); it returns the running service
		after         func(t *testing.T, a *support.App, proxy *messagingtest.Proxy) *support.App
		sameTrace     bool
		maybeTwice    bool
		wrongRegistry bool
	}{
		{"everything runs",
			func(t *testing.T, _ *messagingtest.Proxy) *support.App { return support.Start(t, brokerEnv(b, "")...) },
			func(_ *testing.T, a *support.App, _ *messagingtest.Proxy) *support.App { return a },
			false, false, false},
		{"connection cut, connected again after the request",
			func(t *testing.T, proxy *messagingtest.Proxy) *support.App {
				a := support.Start(t, brokerEnv(b, proxy.URL())...)
				proxy.Cut()
				return a
			},
			func(_ *testing.T, a *support.App, proxy *messagingtest.Proxy) *support.App { proxy.Restore(); return a },
			false, false, false},
		{"stopped after saving and before sending, restarted",
			func(t *testing.T, proxy *messagingtest.Proxy) *support.App {
				proxy.Cut()
				return support.Start(t, brokerEnv(b, proxy.URL())...)
			},
			func(t *testing.T, a *support.App, _ *messagingtest.Proxy) *support.App {
				a.Close()
				return support.Start(t, append(brokerEnv(b, ""), support.OnDatabase(a.DB))...)
			},
			true, false, false},
		{"stopped after sending and before the confirmation, restarted",
			func(t *testing.T, proxy *messagingtest.Proxy) *support.App {
				a := support.Start(t, brokerEnv(b, proxy.URL())...)
				messagingtest.Eventually(10*time.Second, func() bool { return strings.Contains(a.Logs.String(), "messaging.connected") })
				proxy.SwallowReplies()
				return a
			},
			func(t *testing.T, a *support.App, _ *messagingtest.Proxy) *support.App {
				time.Sleep(2 * time.Second) // the event is sent, its confirmation swallowed
				a.Close()
				return support.Start(t, append(brokerEnv(b, ""), support.OnDatabase(a.DB))...)
			},
			false, true, false},
		{"the registry names statistik as publisher of the user event",
			func(t *testing.T, _ *messagingtest.Proxy) *support.App { return support.Start(t, brokerEnv(b, "")...) },
			func(t *testing.T, a *support.App, _ *messagingtest.Proxy) *support.App {
				messagingtest.Eventually(waitEvent, func() bool { return countErrorsAbout(a, userChanged) >= 2 })
				if n := countErrorsAbout(a, userChanged); n < 2 {
					t.Errorf("%d error lines about %s, want one per attempt (at least 2):\n%s", n, userChanged, a.Logs.String())
				}
				b.Setup(t, templateRegistry(t, ""))
				a.Close()
				return support.Start(t, append(brokerEnv(b, ""), support.OnDatabase(a.DB))...)
			},
			false, false, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: the auth service with the building block, the topology from the template's registry (or the wrong
			// one of the case); a consumer records the deliveries of the user event; a span "anfrage" is active
			_, tracer := messagingtest.RecordSpans(t)
			wrong := ""
			if tc.wrongRegistry {
				wrong = "statistik"
			}
			b.Setup(t, templateRegistry(t, wrong))
			logs := &messagingtest.Logs{}
			rec := &messagingtest.Recorder{}
			subscriber := messagingtest.Connect(t, b.Config(consumer, "", logs), logs)
			subscriber.Subscribe(userChanged, rec.Handler(nil))
			proxy := messagingtest.NewProxy(t, b.URL)
			a := tc.before(t, proxy)
			ctx, span := tracer.Start(context.Background(), "anfrage")
			name := "carla" + strings.ToLower(messagingtest.Prefix("")[1:7])

			// when: an admin creates a user in a request with the active span
			w := createInSpan(ctx, a, adminToken(t, a), name)
			span.End()

			// then: the user is saved; after what follows (reconnect, restart, corrected setup) the event arrives —
			// every delivery with the same ID and time; in the variant with a restart in the trace of the request
			if w.Code != http.StatusCreated {
				t.Fatalf("status %d, want 201: %s", w.Code, w.Body.String())
			}
			var created struct {
				ID string `json:"user_id"`
			}
			_ = json.Unmarshal(w.Body.Bytes(), &created)
			a = tc.after(t, a, proxy)
			messagingtest.Eventually(waitEvent, func() bool { return len(about(rec, created.ID)) > 0 })
			deliveries := about(rec, created.ID)
			if len(deliveries) == 0 {
				t.Fatalf("no event about the user %s arrived; log of the service:\n%s", created.ID, a.Logs.String())
			}
			if len(deliveries) > 1 && !tc.maybeTwice {
				t.Errorf("%d deliveries, want one", len(deliveries))
			}
			for _, d := range deliveries {
				if d.Delivery.ID != deliveries[0].Delivery.ID || !d.Delivery.OccurredAt.Equal(deliveries[0].Delivery.OccurredAt) {
					t.Errorf("deliveries differ in ID or time: %+v and %+v", d.Delivery, deliveries[0].Delivery)
				}
				if d.Delivery.Name != userChanged {
					t.Errorf("delivery of %q, want %s", d.Delivery.Name, userChanged)
				}
			}
			if want := trace.SpanContextFromContext(ctx).TraceID().String(); tc.sameTrace && deliveries[0].TraceID != want {
				t.Errorf("processing in trace %s, want the trace of the request %s", deliveries[0].TraceID, want)
			}
		})
	}
}

// TC-008, the example added by 050 — two changes while RabbitMQ is away arrive in their order.
func TestTC008_008_EventsWaitingForRabbitMQKeepTheirOrder(t *testing.T) {
	// given: the auth service without a connection to RabbitMQ; an admin creates a person and deactivates it
	b := messagingtest.FromEnv(t)
	b.Setup(t, templateRegistry(t, ""))
	logs, rec := &messagingtest.Logs{}, &messagingtest.Recorder{}
	messagingtest.Connect(t, b.Config(consumer, "", logs), logs).Subscribe(userChanged, rec.Handler(nil))
	proxy := messagingtest.NewProxy(t, b.URL)
	proxy.Cut()
	a := support.Start(t, brokerEnv(b, proxy.URL())...)
	token := adminToken(t, a)
	created := a.Do(http.MethodPost, "/auth/users", map[string]string{"name": "clara", "role": "user", "password": claraSecret}, token, "")
	if created.Code != http.StatusCreated {
		t.Fatalf("given: create %d: %s", created.Code, created.Body)
	}
	id, _ := support.Body(t, created)["user_id"].(string)
	if w := a.Do(http.MethodPost, "/auth/users/"+id+"/deactivate", nil, token, ""); w.Code != http.StatusOK {
		t.Fatalf("given: deactivate %d: %s", w.Code, w.Body)
	}

	// when: RabbitMQ is there again
	proxy.Restore()
	messagingtest.Eventually(waitEvent, func() bool { return len(about(rec, id)) >= 2 })

	// then
	var states []string
	for _, d := range about(rec, id) {
		var body struct {
			Status string `json:"status"`
		}
		if err := json.Unmarshal(d.Delivery.Body, &body); err != nil {
			t.Fatal(err)
		}
		states = append(states, body.Status)
	}
	if !slices.Equal(states, []string{"active", "deactivated"}) {
		t.Errorf("events %v, want active, then deactivated; log of the service:\n%s", states, a.Logs.String())
	}
}

// countErrorsAbout counts the error lines of the service that name the event.
func countErrorsAbout(a *support.App, event string) int {
	n := 0
	for _, line := range strings.Split(a.Logs.String(), "\n") {
		if strings.Contains(line, `"severity_text":"ERROR"`) && strings.Contains(line, event) {
			n++
		}
	}
	return n
}
