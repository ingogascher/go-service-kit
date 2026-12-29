//go:build integration

package integration

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"

	"github.com/ingogascher/go-service-kit/messaging"
	"github.com/ingogascher/go-service-kit/messaging/messagingtest"
	"github.com/ingogascher/go-service-kit/rabbitmqsetup"
)

// TC-004 — a service receives only what the registry names it a consumer of (S-004, S-006, S-018).
func TestTC008_004_ReceiveOnlyWhatTheRegistryNames(t *testing.T) {
	b := messagingtest.FromEnv(t)
	type situation struct {
		p        string
		reg      rabbitmqsetup.Registry
		logs     *messagingtest.Logs
		received *messagingtest.Recorder
	}
	own := func(s situation) string { return messaging.QueueName(s.p+"statistik", s.p+"konto.angelegt.v1") }
	mahnungs := func(s situation) string { return messaging.QueueName(s.p+"mahnung", s.p+"konto.angelegt.v1") }
	cases := []struct {
		name string
		act  func(t *testing.T, s situation) error
		then func(t *testing.T, s situation, err error)
	}{
		{"statistik receives from its queue for konto.angelegt.v1",
			func(t *testing.T, s situation) error {
				subscribe(t, b, s.p+"statistik", s.p+"konto.angelegt.v1", s.logs, s.received.Handler(nil))
				return nil
			},
			func(t *testing.T, s situation, _ error) {
				messagingtest.Eventually(wait, func() bool { return len(s.received.Calls()) > 0 })
				if len(s.received.Calls()) == 0 {
					t.Error("the event did not arrive")
				}
			}},
		{"statistik reads the queue of mahnung",
			func(t *testing.T, s situation) error {
				ch := channelOf(t, b, s.p+"statistik")
				deliveries, err := ch.ConsumeWithContext(t.Context(), mahnungs(s), "", false, false, false, false, nil)
				if err == nil {
					select {
					case <-deliveries:
					case <-time.After(time.Second):
					}
				}
				return err
			},
			func(t *testing.T, s situation, err error) {
				if err == nil {
					t.Error("reading the queue of mahnung was not refused")
				}
				if n := b.Depth(t, mahnungs(s)); n != 1 {
					t.Errorf("queue of mahnung holds %d events, want its 1", n)
				}
			}},
		{"statistik declares a queue",
			func(t *testing.T, s situation) error {
				_, err := channelOf(t, b, s.p+"statistik").QueueDeclare(s.p+"statistik.eigene", true, false, false, false, nil)
				return err
			},
			func(t *testing.T, s situation, err error) {
				if err == nil {
					t.Error("declaring a queue was not refused")
				}
				if b.Exists(t, s.p+"statistik.eigene") {
					t.Error("the new queue exists")
				}
			}},
		{"statistik binds its queue to konto.geloescht.v1",
			func(t *testing.T, s situation) error {
				return channelOf(t, b, s.p+"statistik").QueueBind(own(s), s.p+"konto.geloescht.v1", messaging.EventsExchange, false, nil)
			},
			func(t *testing.T, s situation, err error) {
				if err == nil {
					t.Error("binding was not refused")
				}
				if keys := b.Bindings(t, messaging.EventsExchange, own(s)); !slices.Equal(keys, []string{s.p + "konto.angelegt.v1"}) {
					t.Errorf("bindings of %s: %v, want only %skonto.angelegt.v1", own(s), keys, s.p)
				}
			}},
		{"statistik signs in to the management API",
			func(t *testing.T, s situation) error {
				if status := b.Management(t, s.p+"statistik", messagingtest.Password(s.p+"statistik"), "/api/overview", nil); status != http.StatusOK {
					return errors.New(http.StatusText(status))
				}
				return nil
			},
			func(t *testing.T, _ situation, err error) {
				if err == nil {
					t.Error("statistik was let into the management API")
				}
			}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: the topology of the test registry; one event in every queue; signed in as statistik
			p := messagingtest.Prefix("t004")
			s := situation{p: p, reg: messagingtest.TestRegistry(p), logs: &messagingtest.Logs{}, received: &messagingtest.Recorder{}}
			b.Setup(t, s.reg)
			for name := range s.reg.Events {
				b.Put(t, messaging.EventsExchange, name, messagingtest.Raw(messagingtest.NewEvent(name, "v").ID, name, []byte(`{"konto_id":"v"}`)))
			}

			// when
			err := tc.act(t, s)

			// then
			tc.then(t, s, err)
		})
	}
}

// channelOf is an AMQP channel of the service, outside the messaging package.
func channelOf(t *testing.T, b messagingtest.Broker, service string) *amqp.Channel {
	t.Helper()
	ch, err := b.Dial(t, service).Channel()
	if err != nil {
		t.Fatalf("given: channel: %v", err)
	}
	return ch
}

// TC-011 — acknowledged only after success (S-011).
func TestTC008_011_AcknowledgedOnlyAfterSuccess(t *testing.T) {
	b := messagingtest.FromEnv(t)
	cases := []struct {
		name      string
		cuts      bool // the connection of mahnung is cut during each processing
		wantCalls int
		wantDLQ   int
	}{
		{"processing succeeds", false, 1, 0},
		{"connection cut during processing, five times in a row", true, 5, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: one event in the queue of mahnung; mahnung behind a proxy that the variant cuts during processing
			p := messagingtest.Prefix("t011")
			b.Setup(t, messagingtest.TestRegistry(p))
			event := p + "konto.angelegt.v1"
			queue := messaging.QueueName(p+"mahnung", event)
			e := messagingtest.NewEvent(event, "k-1")
			b.Put(t, "", queue, messagingtest.Raw(e.ID, e.Name, e.Body))
			proxy := messagingtest.NewProxy(t, b.URL)
			logs := &messagingtest.Logs{}
			mahnung := &messagingtest.Recorder{}
			handler := mahnung.Handler(nil)
			if tc.cuts {
				handler = func(ctx context.Context, d messaging.Delivery) error {
					mahnung.Record(ctx, d)
					proxy.Cut()
					proxy.Restore()
					select {
					case <-ctx.Done():
					case <-time.After(time.Second):
					}
					return nil
				}
			}

			// when
			subscribeWith(t, b.Config(p+"mahnung", proxy.URL(), logs), event, logs, handler)

			// then
			dlq := messaging.DeadLetterQueueName(p+"mahnung", event)
			messagingtest.Eventually(30*time.Second, func() bool {
				return len(mahnung.Calls()) >= tc.wantCalls && b.Depth(t, queue) == 0 && b.Depth(t, dlq) == tc.wantDLQ
			})
			time.Sleep(2 * time.Second) // no further delivery after the last one
			if n := len(mahnung.Calls()); n != tc.wantCalls {
				t.Errorf("%d deliveries, want %d", n, tc.wantCalls)
			}
			if n := b.Depth(t, queue); n != 0 {
				t.Errorf("queue holds %d events, want 0", n)
			}
			if n := b.Depth(t, dlq); n != tc.wantDLQ {
				t.Errorf("dead-letter queue holds %d events, want %d", n, tc.wantDLQ)
			}
		})
	}
}

// shortPlan is the retry plan of the tests (the documented option Config.Retry, shortened).
var shortPlan = messaging.RetryPlan{First: 300 * time.Millisecond, Attempts: 5}

// TC-012 — retries with growing waits, then the dead-letter queue (S-012, S-029, S-016).
func TestTC008_012_RetriesThenDeadLetter(t *testing.T) {
	b := messagingtest.FromEnv(t)
	cases := []struct {
		name     string
		failing  int // the first n attempts fail
		attempts int
		wantDLQ  int
		variant  retryVariant
	}{
		{"fails at every attempt", 99, 5, 1, plainEvent},
		{"fails at the first four", 4, 5, 0, plainEvent},
		{"fails at every attempt; a second event fails once while the first waits for its fourth", 99, 5, 1, secondEventMeanwhile},
		{"fails at every attempt; the event has no type (sender without the Go package)", 99, 5, 1, untypedEvent},
		{"fails at every attempt; given back from the dead-letter queue as in the README", 99, 5, 1, returnedFromDeadLetters},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: one event in the queue of mahnung; its processing fails at the attempts of the case
			const secret = "inhalt-geheim-4711"
			g := givenRetryEvent(t, b, tc.variant, secret)
			e, logs, mahnung, second := g.event, g.logs, g.mahnung, g.second
			dlq := messaging.DeadLetterQueueName(g.consumer, e.Name)

			// when: mahnung receives until nothing more comes
			whenReceivingUntilNothingMore(t, b, g, tc.failing, func() bool {
				return len(mahnung.Calls()) >= tc.attempts && b.Depth(t, dlq) == tc.wantDLQ
			})

			// then
			calls := mahnung.Calls()
			if len(calls) != tc.attempts {
				t.Fatalf("%d attempts, want %d", len(calls), tc.attempts)
			}
			if n := b.Depth(t, dlq); n != tc.wantDLQ {
				t.Errorf("dead-letter queue holds %d events, want %d", n, tc.wantDLQ)
			}
			for i := 1; i < len(calls); i++ {
				if gap, least := calls[i].At.Sub(calls[i-1].At), shortPlan.Delay(i+1); gap < least {
					t.Errorf("attempt %d came %v after attempt %d, want at least %v", i+1, gap, i, least)
				}
			}
			about := logs.Count(messagingtest.Naming(e.ID))
			named := logs.Count(messagingtest.Naming(e.ID, e.Name))
			if about < tc.attempts-1 || named != about {
				t.Errorf("%d log lines about the event, %d of them name it and its ID; want at least %d, all naming both:\n%s",
					about, named, tc.attempts-1, logs.String())
			}
			if strings.Contains(logs.String(), secret) {
				t.Errorf("a log line holds a value of the content:\n%s", logs.String())
			}
			if tc.variant == secondEventMeanwhile {
				again := second.Calls()
				if len(again) != 2 {
					t.Fatalf("the second event came %d times, want twice (fails once, then succeeds)", len(again))
				}
				if gap, least := again[1].At.Sub(again[0].At), shortPlan.Delay(2); gap < least {
					t.Errorf("the second event came again %v after its first attempt, want at least %v", gap, least)
				}
				if !again[1].At.Before(calls[3].At) {
					t.Errorf("the second event came again at %v, after the fourth attempt of the first (%v); want before",
						again[1].At.Format(time.StampMilli), calls[3].At.Format(time.StampMilli))
				}
			}
		})
	}
}

// retryVariant is how the event of a row of TC-012 comes about.
type retryVariant int

const (
	plainEvent              retryVariant = iota // as the package sends it
	secondEventMeanwhile                        // a second event arrives while the first waits for its fourth attempt
	untypedEvent                                // without the type property (a sender without the Go package)
	returnedFromDeadLetters                     // failed five times, then given back from the dead-letter queue
)

// retryEvent is the situation of a row of TC-012.
type retryEvent struct {
	consumer    string
	queue       string
	event       messaging.Event
	secondEvent messaging.Event
	variant     retryVariant
	logs        *messagingtest.Logs
	mahnung     *messagingtest.Recorder // the calls of the event
	second      *messagingtest.Recorder // the calls of the second event (variant secondEventMeanwhile)
}

// givenRetryEvent puts the event of the variant into the queue of mahnung (the test registry with a new prefix).
func givenRetryEvent(t *testing.T, b messagingtest.Broker, variant retryVariant, value string) retryEvent {
	t.Helper()
	p := messagingtest.Prefix("t012")
	b.Setup(t, messagingtest.TestRegistry(p))
	name := p + "konto.angelegt.v1"
	g := retryEvent{
		consumer: p + "mahnung", queue: messaging.QueueName(p+"mahnung", name),
		event: messagingtest.NewEvent(name, value), secondEvent: messagingtest.NewEvent(name, value),
		variant: variant, logs: &messagingtest.Logs{}, mahnung: &messagingtest.Recorder{}, second: &messagingtest.Recorder{},
	}
	raw := messagingtest.Raw(g.event.ID, g.event.Name, g.event.Body)
	if variant == untypedEvent {
		raw.Type = ""
	}
	b.Put(t, "", g.queue, raw)
	if variant == returnedFromDeadLetters {
		givenDeadLetteredAndReturned(t, b, g.consumer, name)
	}
	return g
}

// whenReceivingUntilNothingMore subscribes mahnung with the shortened plan — the event fails at its first failing
// attempts, the second event at its first — puts the second event while the first waits for its fourth attempt
// (variant secondEventMeanwhile) and waits until done holds, then until nothing more comes.
func whenReceivingUntilNothingMore(t *testing.T, b messagingtest.Broker, g retryEvent, failing int, done func() bool) {
	t.Helper()
	cfg := b.Config(g.consumer, "", g.logs)
	cfg.Retry = shortPlan
	subscribeWith(t, cfg, g.event.Name, g.logs, func(ctx context.Context, d messaging.Delivery) error {
		recorder, fails := g.mahnung, failing
		if d.ID == g.secondEvent.ID {
			recorder, fails = g.second, 1
		}
		recorder.Record(ctx, d)
		if d.Attempt <= fails {
			return errProcessing
		}
		return nil
	})
	if g.variant == secondEventMeanwhile {
		messagingtest.Eventually(wait, func() bool { return len(g.mahnung.Calls()) >= 3 })
		b.Put(t, "", g.queue, messagingtest.Raw(g.secondEvent.ID, g.secondEvent.Name, g.secondEvent.Body))
	}
	messagingtest.Eventually(30*time.Second, done)
	time.Sleep(3 * time.Second)
}

// givenDeadLetteredAndReturned lets the event in the queue of the consumer fail at all five attempts until it lies in
// the dead-letter queue, then gives it back into the queue as the README describes (shovel: properties and headers
// unchanged).
func givenDeadLetteredAndReturned(t *testing.T, b messagingtest.Broker, consumer, event string) {
	t.Helper()
	logs := &messagingtest.Logs{}
	cfg := b.Config(consumer, "", logs)
	cfg.Retry = shortPlan
	c := subscribeWith(t, cfg, event, logs, func(context.Context, messaging.Delivery) error { return errProcessing })
	dlq := messaging.DeadLetterQueueName(consumer, event)
	if !messagingtest.Eventually(30*time.Second, func() bool { return b.Depth(t, dlq) == 1 }) {
		t.Fatalf("given: the event did not reach the dead-letter queue:\n%s", logs.String())
	}
	c.Close()
	if n := b.Return(t, dlq, messaging.QueueName(consumer, event)); n != 1 {
		t.Fatalf("given: %d events given back from the dead-letter queue, want 1", n)
	}
}

// kontoAngelegt is the payload mahnung reads in TC-013.
type kontoAngelegt struct {
	KontoID string `json:"konto_id"`
}

func (k kontoAngelegt) Validate() error {
	if k.KontoID == "" {
		return errors.New("konto_id is required")
	}
	return nil
}

// TC-013 — an unreadable event goes to the dead-letter queue at once (S-013, S-016).
func TestTC008_013_UnreadableGoesToTheDeadLetterQueue(t *testing.T) {
	b := messagingtest.FromEnv(t)
	cases := []struct {
		name      string
		body      string
		processed bool
	}{
		{"content is no JSON", `konto_id=inhalt-geheim-4711`, false},
		{"a required field of the wrong type", `{"konto_id": 471147114711}`, false},
		{"the example with a field the schema does not know", `{"konto_id": "k-1", "neu": "inhalt-geheim-4711"}`, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: in the queue of mahnung the event of the case, put there by the administrator past the publisher, with
			// name and ID like one sent by the package
			p := messagingtest.Prefix("t013")
			b.Setup(t, messagingtest.TestRegistry(p))
			event := p + "konto.angelegt.v1"
			id := messagingtest.NewEvent(event, "").ID
			b.Put(t, "", messaging.QueueName(p+"mahnung", event), messagingtest.Raw(id, event, []byte(tc.body)))
			logs := &messagingtest.Logs{}
			var mu sync.Mutex
			calls := 0
			cfg := b.Config(p+"mahnung", "", logs)
			cfg.Retry = shortPlan

			// when
			subscribeWith(t, cfg, event, logs, messaging.Typed(func(context.Context, messaging.Delivery, kontoAngelegt) error {
				mu.Lock()
				defer mu.Unlock()
				calls++
				return nil
			}))

			// then
			dlq := messaging.DeadLetterQueueName(p+"mahnung", event)
			waitQueue := messaging.WaitQueueName(p+"mahnung", event, 2)
			messagingtest.Eventually(wait, func() bool {
				mu.Lock()
				defer mu.Unlock()
				return calls > 0 || b.Depth(t, dlq) > 0
			})
			time.Sleep(2 * time.Second)
			mu.Lock()
			got := calls
			mu.Unlock()
			if tc.processed {
				if got != 1 || b.Depth(t, dlq) != 0 {
					t.Errorf("processing called %d times, dead-letter queue holds %d; want processed once, not dead-lettered", got, b.Depth(t, dlq))
				}
				return
			}
			if got != 0 {
				t.Errorf("processing of mahnung called %d times, want never", got)
			}
			if n, w := b.Depth(t, dlq), b.Depth(t, waitQueue); n != 1 || w != 0 {
				t.Errorf("dead-letter queue holds %d, wait queue %d; want 1 and 0 (one attempt)", n, w)
			}
			if logs.Count(messagingtest.Naming(id, event)) == 0 {
				t.Errorf("no log line names the event and its ID:\n%s", logs.String())
			}
			// the number is long: a random trace or span ID can hold a short one by chance
			if strings.Contains(logs.String(), "inhalt-geheim") || strings.Contains(logs.String(), "471147114711") {
				t.Errorf("a log line holds the content:\n%s", logs.String())
			}
		})
	}
}

// TC-015 — a bounded number of unacknowledged events (S-015).
func TestTC008_015_BoundedUnacknowledged(t *testing.T) {
	// given: 200 events in the queue of mahnung; the processing of mahnung holds until the test releases it
	b := messagingtest.FromEnv(t)
	p := messagingtest.Prefix("t015")
	b.Setup(t, messagingtest.TestRegistry(p))
	event := p + "konto.angelegt.v1"
	queue := messaging.QueueName(p+"mahnung", event)
	for range 200 {
		e := messagingtest.NewEvent(event, "k")
		b.Put(t, "", queue, messagingtest.Raw(e.ID, e.Name, e.Body))
	}
	release := make(chan struct{})
	defer close(release)
	started := make(chan struct{}, 1)
	logs := &messagingtest.Logs{}

	// when
	subscribe(t, b, p+"mahnung", event, logs, func(ctx context.Context, _ messaging.Delivery) error {
		select {
		case started <- struct{}{}:
		default:
		}
		select {
		case <-release:
		case <-ctx.Done():
		}
		return nil
	})

	// then: while the processing holds, at most the documented number are unacknowledged, at least 150 wait in RabbitMQ
	select {
	case <-started:
	case <-time.After(wait):
		t.Fatal("processing never started")
	}
	time.Sleep(2 * time.Second)
	ready := b.Depth(t, queue)
	if unacked := 200 - ready; unacked > messaging.DefaultPrefetch {
		t.Errorf("%d events unacknowledged, want at most %d", unacked, messaging.DefaultPrefetch)
	}
	if ready < 150 {
		t.Errorf("%d events wait in RabbitMQ, want at least 150", ready)
	}
}
