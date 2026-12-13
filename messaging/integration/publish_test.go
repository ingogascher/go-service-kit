//go:build integration

// Package integration tests the messaging package against the disposable broker of the dev container of the auth
// service (make test-functional there; build tag integration — service gates without a broker skip it).
package integration

import (
	"context"
	"testing"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
	"go.opentelemetry.io/otel/trace"

	"github.com/ingogascher/go-service-kit/messaging"
	"github.com/ingogascher/go-service-kit/messaging/messagingtest"
	"github.com/ingogascher/go-service-kit/rabbitmqsetup"
)

// wait is how long a test waits for a delivery.
const wait = 15 * time.Second

// TC-003 — a service publishes only what the registry names it the publisher of (S-003, S-007, S-018, S-028).
func TestTC008_003_PublishOnlyWhatTheRegistryNames(t *testing.T) {
	b := messagingtest.FromEnv(t)
	cases := []struct {
		name      string
		event     string
		accepted  bool
		consumers []string
	}{
		{"konto.angelegt.v1", "konto.angelegt.v1", true, []string{"mahnung", "statistik"}},
		{"statistik.berechnet.v1, published by statistik", "statistik.berechnet.v1", false, nil},
		{"konto.gesperrt.v1, only in a newer registry", "konto.gesperrt.v1", false, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: the topology of the test registry; konto is connected
			p := messagingtest.Prefix("t003")
			reg := messagingtest.TestRegistry(p)
			b.Setup(t, reg)
			logs := &messagingtest.Logs{}
			konto := messagingtest.Connect(t, b.Config(p+"konto", "", logs), logs)
			e := messagingtest.NewEvent(p+tc.event, "k-1")

			// when
			err := konto.Publish(t.Context(), e)

			// then
			if !tc.accepted {
				if err == nil {
					t.Error("publish accepted, want an error for the caller")
				}
				if logs.Count(func(l messagingtest.Line) bool {
					return messagingtest.Errors(p+"konto")(l) && messagingtest.Naming(e.Name, p+"konto")(l)
				}) == 0 {
					t.Errorf("no error line naming %s and %skonto:\n%s", e.Name, p, logs.String())
				}
				for _, q := range allQueues(reg) {
					if n := b.Depth(t, q); n != 0 {
						t.Errorf("queue %s holds %d messages, want 0", q, n)
					}
				}
				return
			}
			if err != nil {
				t.Fatalf("publish: %v", err)
			}
			for _, c := range tc.consumers {
				q := messaging.QueueName(p+c, e.Name)
				if n := b.Depth(t, q); n != 1 {
					t.Errorf("queue %s holds %d messages, want 1", q, n)
					continue
				}
				if d, _ := b.Peek(t, q); d.DeliveryMode != amqp.Persistent {
					t.Errorf("message in %s is not persistent (delivery mode %d)", q, d.DeliveryMode)
				}
			}
		})
	}
}

// TC-005 — a queue of its own per consumer, one instance per delivery (S-005, S-027).
func TestTC008_005_OwnQueuePerConsumer(t *testing.T) {
	b := messagingtest.FromEnv(t)
	cases := []ownQueueCase{
		{"mahnung once, statistik twice", 2, false, false},
		{"mahnung not running, then started", 0, true, false},
		{"statistik.berechnet.v1 without consumer", 0, false, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: the topology of the test registry; the instances of the variant
			g := givenOwnQueues(t, b, tc)
			mahnung, statistiks, reg := g.mahnung, g.statistiks, g.reg

			// when: 20 events konto.angelegt.v1 (mahnung starts afterwards, if late) — or one statistik.berechnet.v1
			ids, errs := publishOwnQueueVariant(t, b, tc, g)

			// then
			for _, err := range errs {
				if err != nil {
					t.Fatalf("publish: %v", err)
				}
			}
			if tc.onlyStatistik {
				for _, q := range allQueues(reg) {
					if n := b.Depth(t, q); n != 0 {
						t.Errorf("queue %s holds %d messages, want 0", q, n)
					}
				}
				return
			}
			messagingtest.Eventually(wait, func() bool { return len(mahnung.IDs()) == len(ids) })
			checkEach(t, "mahnung", mahnung.IDs(), ids)
			if tc.statistiks > 0 {
				together := map[string]int{}
				messagingtest.Eventually(wait, func() bool {
					together = map[string]int{}
					for _, s := range statistiks {
						for id, n := range s.IDs() {
							together[id] += n
						}
					}
					return len(together) == len(ids)
				})
				for id, n := range together {
					if n != 1 {
						t.Errorf("statistik instances together processed %s %d times, want once", id, n)
					}
				}
				checkEach(t, "statistik (together)", together, ids)
			}
		})
	}
}

// ownQueueCase is a variant of TC-005.
type ownQueueCase struct {
	name          string
	statistiks    int  // instances of statistik
	mahnungLate   bool // mahnung starts only after the publish
	onlyStatistik bool // statistik publishes statistik.berechnet.v1 instead
}

// ownQueues is the given of a TC-005 variant: the topology, the consumers that run and the publishing client.
type ownQueues struct {
	p          string
	reg        rabbitmqsetup.Registry
	logs       *messagingtest.Logs
	event      string
	mahnung    *messagingtest.Recorder
	statistiks []*messagingtest.Recorder
	client     *messaging.Client
}

// givenOwnQueues builds the topology of the test registry and starts the consumers of the variant.
func givenOwnQueues(t *testing.T, b messagingtest.Broker, tc ownQueueCase) ownQueues {
	t.Helper()
	p := messagingtest.Prefix("t005")
	reg := messagingtest.TestRegistry(p)
	b.Setup(t, reg)
	logs := &messagingtest.Logs{}
	event := p + "konto.angelegt.v1"
	mahnung := &messagingtest.Recorder{}
	if !tc.mahnungLate && !tc.onlyStatistik {
		subscribe(t, b, p+"mahnung", event, logs, mahnung.Handler(nil))
	}
	statistiks := make([]*messagingtest.Recorder, tc.statistiks)
	for i := range statistiks {
		statistiks[i] = &messagingtest.Recorder{}
		subscribe(t, b, p+"statistik", event, logs, statistiks[i].Handler(nil))
	}
	publisher := p + "konto"
	if tc.onlyStatistik {
		publisher = p + "statistik"
	}
	client := messagingtest.Connect(t, b.Config(publisher, "", logs), logs)
	return ownQueues{p: p, reg: reg, logs: logs, event: event, mahnung: mahnung, statistiks: statistiks, client: client}
}

// publishOwnQueueVariant publishes the events of the variant and starts a late mahnung afterwards.
func publishOwnQueueVariant(t *testing.T, b messagingtest.Broker, tc ownQueueCase, g ownQueues) ([]string, []error) {
	t.Helper()
	var ids []string
	var errs []error
	if tc.onlyStatistik {
		errs = append(errs, g.client.Publish(t.Context(), messagingtest.NewEvent(g.p+"statistik.berechnet.v1", "s-1")))
		return ids, errs
	}
	for i := range 20 {
		e := messagingtest.NewEvent(g.event, "k-"+string(rune('a'+i)))
		ids = append(ids, e.ID)
		errs = append(errs, g.client.Publish(t.Context(), e))
	}
	if tc.mahnungLate {
		subscribe(t, b, g.p+"mahnung", g.event, g.logs, g.mahnung.Handler(nil))
	}
	return ids, errs
}

// checkEach fails unless every ID was processed.
func checkEach(t *testing.T, who string, got map[string]int, ids []string) {
	t.Helper()
	for _, id := range ids {
		if got[id] == 0 {
			t.Errorf("%s did not process %s (processed %d of %d)", who, id, len(got), len(ids))
			return
		}
	}
}

// subscribe connects the service and receives the event with the handler.
func subscribe(t *testing.T, b messagingtest.Broker, service, event string, logs *messagingtest.Logs, h messaging.Handler) *messaging.Client {
	t.Helper()
	return subscribeWith(t, b.Config(service, "", logs), event, logs, h)
}

func subscribeWith(t *testing.T, cfg messaging.Config, event string, logs *messagingtest.Logs, h messaging.Handler) *messaging.Client {
	t.Helper()
	c := messagingtest.Connect(t, cfg, logs)
	c.Subscribe(event, h)
	return c
}

// TC-009 — ID, name and time; a retry keeps them (S-009).
func TestTC008_009_IDNameAndTime(t *testing.T) {
	// given: konto and mahnung connected; mahnung fails at the first attempt of each event
	b := messagingtest.FromEnv(t)
	p := messagingtest.Prefix("t009")
	b.Setup(t, messagingtest.TestRegistry(p))
	logs := &messagingtest.Logs{}
	event := p + "konto.angelegt.v1"
	mahnung := &messagingtest.Recorder{}
	cfg := b.Config(p+"mahnung", "", logs)
	cfg.Retry = messaging.RetryPlan{First: 200 * time.Millisecond, Attempts: 5}
	subscribeWith(t, cfg, event, logs, mahnung.Handler(func(d messaging.Delivery) error {
		if d.Attempt == 1 {
			return errFirstAttempt
		}
		return nil
	}))
	konto := messagingtest.Connect(t, b.Config(p+"konto", "", logs), logs)
	first, second := messagingtest.NewEvent(event, "k-1"), messagingtest.NewEvent(event, "k-2")

	// when
	errs := []error{konto.Publish(t.Context(), first), konto.Publish(t.Context(), second)}

	// then: each delivery carries ID, name and the time of origin; the IDs differ; the retry carries the same ID and
	// time as the first attempt
	for _, err := range errs {
		if err != nil {
			t.Fatalf("publish: %v", err)
		}
	}
	if first.ID == second.ID {
		t.Fatal("both events have the same ID")
	}
	messagingtest.Eventually(wait, func() bool { return len(mahnung.Of(first.ID)) >= 2 && len(mahnung.Of(second.ID)) >= 2 })
	for _, e := range []messaging.Event{first, second} {
		calls := mahnung.Of(e.ID)
		if len(calls) < 2 {
			t.Fatalf("%s: %d deliveries, want the first attempt and a retry", e.ID, len(calls))
		}
		for _, c := range calls {
			d := c.Delivery
			if d.Name != event {
				t.Errorf("%s: name %q, want %q", e.ID, d.Name, event)
			}
			if d.OccurredAt.IsZero() || d.OccurredAt.Sub(e.OccurredAt).Abs() > time.Second {
				t.Errorf("%s: time %v, want the time of origin %v", e.ID, d.OccurredAt, e.OccurredAt)
			}
			if !d.OccurredAt.Equal(calls[0].Delivery.OccurredAt) {
				t.Errorf("%s: retry has time %v, first attempt %v", e.ID, d.OccurredAt, calls[0].Delivery.OccurredAt)
			}
		}
	}
}

// TC-010 — one trace across the queue (S-010).
func TestTC008_010_OneTraceAcrossTheQueue(t *testing.T) {
	// given: a span "anfrage" is active; konto and mahnung connected
	_, tracer := messagingtest.RecordSpans(t)
	b := messagingtest.FromEnv(t)
	p := messagingtest.Prefix("t010")
	b.Setup(t, messagingtest.TestRegistry(p))
	logs := &messagingtest.Logs{}
	event := p + "konto.angelegt.v1"
	mahnung := &messagingtest.Recorder{}
	subscribe(t, b, p+"mahnung", event, logs, mahnung.Handler(nil))
	konto := messagingtest.Connect(t, b.Config(p+"konto", "", logs), logs)
	ctx, span := tracer.Start(t.Context(), "anfrage")
	defer span.End()

	// when: konto publishes in the span, mahnung processes it
	err := publishNew(ctx, konto, event)

	// then: the span of the processing has the trace ID of "anfrage"
	if err != nil {
		t.Fatalf("publish: %v", err)
	}
	messagingtest.Eventually(wait, func() bool { return len(mahnung.Calls()) > 0 })
	calls := mahnung.Calls()
	if len(calls) == 0 {
		t.Fatal("mahnung processed nothing")
	}
	if want := trace.SpanContextFromContext(ctx).TraceID().String(); calls[0].TraceID != want {
		t.Errorf("processing in trace %s, want %s (anfrage)", calls[0].TraceID, want)
	}
}

// publishNew builds the event in ctx (with its trace) and publishes it.
func publishNew(ctx context.Context, c *messaging.Client, name string) error {
	e, err := messaging.NewEvent(ctx, name, map[string]string{"konto_id": "k-1"})
	if err != nil {
		return err
	}
	return c.Publish(ctx, e)
}
