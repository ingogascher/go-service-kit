//go:build integration

package integration

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"

	"github.com/ingogascher/go-service-kit/jsonhttp"
	"github.com/ingogascher/go-service-kit/messaging"
	"github.com/ingogascher/go-service-kit/messaging/messagingtest"
	"github.com/ingogascher/go-service-kit/rabbitmqsetup"
	"github.com/ingogascher/go-service-kit/tokencheck"
	"github.com/ingogascher/go-service-kit/tokencheck/tokentest"
)

// annaAsUser is the user of an event anna caused.
var annaAsUser = messaging.User{ID: tokentest.Anna.ID, Role: tokencheck.RoleUser}

// The routes of the service that sends an event per request.
const (
	signedInRoute  = "/angemeldet" // checks the token
	publicRoute    = "/oeffentlich"
	uncheckedRoute = "/ungeprueft" // gets the token, does not check it
)

// 059 TC-001 — the user goes with the event, also into the event of its processing; neither token nor name do
// (S-001, S-002, S-003, S-005, S-006).
func TestTC059_001_UserGoesWithTheEvent(t *testing.T) {
	b := messagingtest.FromEnv(t)
	token := tokentest.Sign(tokentest.K1, tokentest.Standard())
	cases := []struct {
		name     string
		route    string
		token    string
		wantUser bool
	}{
		{"signed in as anna, role user", signedInRoute, token, true},
		{"public route, without token", publicRoute, "", false},
		{"token of anna, the service does not check it", uncheckedRoute, token, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: konto sends konto.angelegt.v1 per request; mahnung sends mahnung.verschickt.v1 when processing it,
			// statistik receives that; the queues of archiv keep both messages as they were sent
			g := givenChainOfEvents(t, b)

			// when
			status := request(t, g.konto, tc.route, tc.token)

			// then
			if status != http.StatusNoContent {
				t.Fatalf("status %d, want 204:\n%s", status, g.logs.String())
			}
			messagingtest.Eventually(wait, func() bool { return len(g.statistik.Calls()) > 0 })
			for who, receiver := range map[string]*messagingtest.Recorder{"first event": g.mahnung, "second event": g.statistik} {
				calls := receiver.Calls()
				if len(calls) != 1 {
					t.Fatalf("%s: %d deliveries, want 1:\n%s", who, len(calls), g.logs.String())
				}
				checkUser(t, who, calls[0], tc.wantUser)
			}
			for _, event := range []string{g.first, g.second} {
				message, ok := b.Peek(t, messaging.QueueName(g.archiv, event))
				if !ok {
					t.Fatalf("no message of %s in the queue of archiv", event)
				}
				text := textOf(t, message)
				if strings.Contains(text, token) || strings.Contains(text, tokentest.Anna.Name) {
					t.Errorf("the message of %s holds the token or the name of the user: %s", event, text)
				}
			}
		})
	}
}

// 059 TC-002 — the user stays the same through the outbox, every retry and the return from the dead-letter queue
// (S-004).
func TestTC059_002_UserStaysThroughOutboxRetryAndDeadLetterQueue(t *testing.T) {
	// given: an event that came about in a request of anna, sent from the outbox, failed at all attempts of mahnung,
	// lies in its dead-letter queue; mahnung goes on receiving and processes the next delivery
	b := messagingtest.FromEnv(t)
	p := messagingtest.Prefix("t059")
	b.Setup(t, messagingtest.TestRegistry(p))
	logs := &messagingtest.Logs{}
	event, mahnung := p+"konto.angelegt.v1", &messagingtest.Recorder{}
	cfg := b.Config(p+"mahnung", "", logs)
	cfg.Retry = shortPlan
	subscribeWith(t, cfg, event, logs, mahnung.Handler(func(messaging.Delivery) error {
		if len(mahnung.Calls()) <= shortPlan.Attempts {
			return errProcessing
		}
		return nil
	}))
	pool := outboxDatabase(t)
	outbox := messaging.NewOutbox(pool, messagingtest.Connect(t, b.Config(p+"konto", "", logs), logs))
	konto := serviceWith(t, func(ctx context.Context) error {
		storeEvent(ctx, t, pool, outbox, event)
		return nil
	})
	if status := request(t, konto, signedInRoute, tokentest.Sign(tokentest.K1, tokentest.Standard())); status != http.StatusNoContent {
		t.Fatalf("given: status %d, want 204", status)
	}
	runOutbox(t, outbox)
	dlq := messaging.DeadLetterQueueName(p+"mahnung", event)
	if !messagingtest.Eventually(30*time.Second, func() bool { return b.Depth(t, dlq) == 1 }) {
		t.Fatalf("given: the event did not reach the dead-letter queue:\n%s", logs.String())
	}

	// when
	b.Return(t, dlq, messaging.QueueName(p+"mahnung", event))

	// then
	want := shortPlan.Attempts + 1
	messagingtest.Eventually(wait, func() bool { return len(mahnung.Calls()) >= want })
	calls := mahnung.Calls()
	if len(calls) != want {
		t.Fatalf("%d deliveries, want %d (every attempt and the one after the return)", len(calls), want)
	}
	for _, c := range calls {
		checkUser(t, "delivery at "+c.At.Format(time.StampMilli), c, true)
	}
}

// chainOfEvents is the situation of TC-001.
type chainOfEvents struct {
	konto              http.Handler
	first, second      string // the events
	archiv             string // consumer of both events that does not run
	mahnung, statistik *messagingtest.Recorder
	logs               *messagingtest.Logs
}

// givenChainOfEvents starts konto, mahnung and statistik on a registry of their own.
func givenChainOfEvents(t *testing.T, b messagingtest.Broker) chainOfEvents {
	t.Helper()
	p := messagingtest.Prefix("t059")
	g := chainOfEvents{
		first: p + "konto.angelegt.v1", second: p + "mahnung.verschickt.v1", archiv: p + "archiv",
		mahnung: &messagingtest.Recorder{}, statistik: &messagingtest.Recorder{}, logs: &messagingtest.Logs{},
	}
	b.Setup(t, rabbitmqsetup.Registry{Events: map[string]rabbitmqsetup.Entry{
		g.first:  {Publisher: p + "konto", Consumers: []string{p + "mahnung", g.archiv}},
		g.second: {Publisher: p + "mahnung", Consumers: []string{p + "statistik", g.archiv}},
	}})
	subscribe(t, b, p+"statistik", g.second, g.logs, g.statistik.Handler(nil))
	mahnung := messagingtest.Connect(t, b.Config(p+"mahnung", "", g.logs), g.logs)
	mahnung.Subscribe(g.first, func(ctx context.Context, d messaging.Delivery) error {
		g.mahnung.Record(ctx, d)
		return publishNew(ctx, mahnung, g.second)
	})
	konto := messagingtest.Connect(t, b.Config(p+"konto", "", g.logs), g.logs)
	g.konto = serviceWith(t, func(ctx context.Context) error { return publishNew(ctx, konto, g.first) })
	return g
}

// serviceWith is a service whose routes all call act with the context of the request; only signedInRoute checks the token.
func serviceWith(t *testing.T, act func(ctx context.Context) error) http.Handler {
	t.Helper()
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := act(r.Context()); err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	verifier := tokencheck.NewVerifier(tokentest.NewSource(tokentest.K1),
		tokencheck.Config{Issuer: tokentest.Issuer, Now: tokentest.NewClock().Now})
	mux := jsonhttp.NewServeMux()
	if err := tokencheck.Register(mux, verifier, []tokencheck.Route{
		{Pattern: "POST " + signedInRoute, Roles: []tokencheck.Role{tokencheck.RoleUser}, Handler: handler},
		{Pattern: "POST " + publicRoute, Public: true, Handler: handler},
		{Pattern: "POST " + uncheckedRoute, Public: true, Handler: handler},
	}); err != nil {
		t.Fatalf("given: routes: %v", err)
	}
	return mux
}

// request sends POST route with the token ("" none) and returns the status.
func request(t *testing.T, service http.Handler, route, token string) int {
	t.Helper()
	r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, route, nil)
	if token != "" {
		tokencheck.SetBearer(r, token)
	}
	w := httptest.NewRecorder()
	service.ServeHTTP(w, r)
	return w.Code
}

// checkUser fails unless the delivery names anna (want) or no user (!want).
func checkUser(t *testing.T, what string, got messagingtest.Received, want bool) {
	t.Helper()
	if got.HasUser != want {
		t.Errorf("%s: has a user: %t (%+v), want %t", what, got.HasUser, got.User, want)
		return
	}
	if want && got.User != annaAsUser {
		t.Errorf("%s: user %+v, want %+v", what, got.User, annaAsUser)
	}
}

// textOf is everything the message carries as text: headers, properties and body.
func textOf(t *testing.T, d amqp.Delivery) string {
	t.Helper()
	d.Acknowledger = nil
	properties, err := json.Marshal(d)
	if err != nil {
		t.Fatalf("message: %v", err)
	}
	return string(properties) + string(d.Body) // JSON shows the body only in base64
}
