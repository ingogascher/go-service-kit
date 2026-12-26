// Package messagingtest is the test support of the messaging package: the disposable broker of the dev container
// (TEST_RABBITMQ_*), the test registry, a proxy that cuts the connection, log and span capture, and the view of an
// administrator on queues. Test support only: production code never imports it.
package messagingtest

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"

	"github.com/ingogascher/go-service-kit/messaging"
	"github.com/ingogascher/go-service-kit/observability"
	"github.com/ingogascher/go-service-kit/rabbitmqsetup"
)

// RetryInterval is the wait between connection attempts in the tests (the documented setting
// RABBITMQ_RETRY_INTERVAL, shortened).
const RetryInterval = 200 * time.Millisecond

// Broker is the disposable broker of the dev container.
type Broker struct {
	// URL is the AMQP address without user, e.g. amqp://host:5672/.
	URL string
	// ManagementURL is its HTTP API, e.g. http://host:15672.
	ManagementURL string
	AdminUser     string
	AdminPassword string
}

// FromEnv is the broker of TEST_RABBITMQ_URL, TEST_RABBITMQ_MANAGEMENT_URL, TEST_RABBITMQ_ADMIN_USER and
// TEST_RABBITMQ_ADMIN_PASSWORD (set by `make dev-up` of the auth service).
func FromEnv(t testing.TB) Broker {
	t.Helper()
	b := Broker{
		URL: os.Getenv("TEST_RABBITMQ_URL"), ManagementURL: os.Getenv("TEST_RABBITMQ_MANAGEMENT_URL"),
		AdminUser: os.Getenv("TEST_RABBITMQ_ADMIN_USER"), AdminPassword: os.Getenv("TEST_RABBITMQ_ADMIN_PASSWORD"),
	}
	if b.URL == "" || b.ManagementURL == "" || b.AdminUser == "" || b.AdminPassword == "" {
		t.Fatal("TEST_RABBITMQ_* is not set (the broker tests run in the dev container of the auth service: make test-functional)")
	}
	return b
}

// Password is the password the tests give a service.
func Password(service string) string { return service + "-geheim-2026" }

// Prefix is a prefix of its own for the service and event names of one case: <tc>-<random>-.
func Prefix(tc string) string {
	random := make([]byte, 3)
	_, _ = rand.Read(random)
	return tc + "-" + hex.EncodeToString(random) + "-"
}

// TestRegistry is the test registry with the prefix: konto.angelegt.v1 (konto → mahnung, statistik),
// konto.geloescht.v1 (konto → mahnung), statistik.berechnet.v1 (statistik, no consumer).
func TestRegistry(p string) rabbitmqsetup.Registry {
	return rabbitmqsetup.Registry{Events: map[string]rabbitmqsetup.Entry{
		p + "konto.angelegt.v1":      {Publisher: p + "konto", Consumers: []string{p + "mahnung", p + "statistik"}},
		p + "konto.geloescht.v1":     {Publisher: p + "konto", Consumers: []string{p + "mahnung"}},
		p + "statistik.berechnet.v1": {Publisher: p + "statistik"},
	}}
}

// Setup builds the topology of the registry with the test passwords, as the start of the stack does; its queues are
// deleted when the test ends (each one costs the broker memory, a few hundred of them its whole limit).
func (b Broker) Setup(t testing.TB, reg rabbitmqsetup.Registry) {
	t.Helper()
	passwords := map[string]string{}
	for _, e := range reg.Events {
		passwords[e.Publisher] = Password(e.Publisher)
		for _, c := range e.Consumers {
			passwords[c] = Password(c)
		}
	}
	cfg := rabbitmqsetup.Config{
		ManagementURL: b.ManagementURL, AdminUser: b.AdminUser, AdminPassword: b.AdminPassword,
		Passwords: passwords, Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	if err := rabbitmqsetup.Apply(t.Context(), cfg, reg); err != nil {
		t.Fatalf("given: setup from the registry: %v", err)
	}
	t.Cleanup(func() { b.deleteQueues(t, reg) })
}

// deleteQueues deletes the queues of every consumer of the registry with what is in them.
func (b Broker) deleteQueues(t testing.TB, reg rabbitmqsetup.Registry) {
	t.Helper()
	ch := b.admin(t)
	for event, e := range reg.Events {
		for _, consumer := range e.Consumers {
			for _, queue := range rabbitmqsetup.ConsumerQueues(consumer, event) {
				if _, err := ch.QueueDelete(queue, false, false, false); err != nil {
					t.Errorf("delete queue %s: %v", queue, err)
					return
				}
			}
		}
	}
}

// Config is the configuration of the service against the broker (or the address of a proxy, "" the broker), logging
// into logs.
func (b Broker) Config(service, address string, logs *Logs) messaging.Config {
	if address == "" {
		address = b.URL
	}
	return messaging.Config{URL: address, User: service, Password: Password(service), Logger: logs.Logger(service),
		RetryInterval: RetryInterval}
}

// Connect starts the client of the configuration and waits up to 10 s for its connection (it does not fail if there
// is none: the case then shows what is missing). The client is closed when the test ends.
func Connect(t testing.TB, cfg messaging.Config, logs *Logs) *messaging.Client {
	t.Helper()
	before := logs.Count(Event("messaging.connected"))
	c := messaging.Connect(t.Context(), cfg)
	t.Cleanup(c.Close)
	Eventually(10*time.Second, func() bool { return logs.Count(Event("messaging.connected")) > before })
	return c
}

// Eventually polls cond until it holds or the timeout passes; it tells whether it held.
func Eventually(timeout time.Duration, cond func() bool) bool {
	for deadline := time.Now().Add(timeout); ; time.Sleep(50 * time.Millisecond) {
		if cond() {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
	}
}

// NewEvent is an event of the name with a new ID, the current time and a body with the given value.
func NewEvent(name, value string) messaging.Event {
	id := make([]byte, 16)
	_, _ = rand.Read(id)
	id[6] = id[6]&0x0f | 0x40
	id[8] = id[8]&0x3f | 0x80
	h := hex.EncodeToString(id)
	body, _ := json.Marshal(map[string]string{"konto_id": value})
	return messaging.Event{ID: h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:],
		Name: name, OccurredAt: time.Now().UTC(), Body: body}
}

// Raw is a message as the messaging package sends an event: ID, name, time, persistent, JSON.
func Raw(id, name string, body []byte) amqp.Publishing {
	return amqp.Publishing{MessageId: id, Type: name, Timestamp: time.Now().UTC(), DeliveryMode: amqp.Persistent,
		ContentType: "application/json", Body: body}
}

// --- administrator view ----------------------------------------------------------------------------------------

func (b Broker) adminURL() string {
	u, _ := url.Parse(b.URL)
	u.User = url.UserPassword(b.AdminUser, b.AdminPassword)
	return u.String()
}

// admin opens a channel as administrator (closed when the test ends).
func (b Broker) admin(t testing.TB) *amqp.Channel {
	t.Helper()
	conn, err := amqp.Dial(b.adminURL())
	if err != nil {
		t.Fatalf("admin connection: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	ch, err := conn.Channel()
	if err != nil {
		t.Fatalf("admin channel: %v", err)
	}
	return ch
}

// Depth is the number of ready messages in the queue (-1 if it does not exist).
func (b Broker) Depth(t testing.TB, queue string) int {
	t.Helper()
	q, err := b.admin(t).QueueDeclarePassive(queue, true, false, false, false, nil)
	if err != nil {
		return -1
	}
	return q.Messages
}

// Exists tells whether the queue exists.
func (b Broker) Exists(t testing.TB, queue string) bool { return b.Depth(t, queue) >= 0 }

// Put publishes the message as administrator to the exchange with the routing key and waits for the confirmation.
func (b Broker) Put(t testing.TB, exchange, key string, p amqp.Publishing) {
	t.Helper()
	ch := b.admin(t)
	if err := ch.Confirm(false); err != nil {
		t.Fatal(err)
	}
	dc, err := ch.PublishWithDeferredConfirmWithContext(t.Context(), exchange, key, false, false, p)
	if err != nil {
		t.Fatalf("put: %v", err)
	}
	if ok, err := dc.WaitContext(t.Context()); !ok || err != nil {
		t.Fatalf("put not confirmed: %v", err)
	}
}

// Peek is the first ready message of the queue (it stays in the queue); false if there is none.
func (b Broker) Peek(t testing.TB, queue string) (amqp.Delivery, bool) {
	t.Helper()
	ch := b.admin(t)
	d, ok, err := ch.Get(queue, false)
	if err != nil || !ok {
		return amqp.Delivery{}, false
	}
	_ = d.Nack(false, true)
	return d, true
}

// Return moves every ready message of the queue from into the queue to, properties and headers unchanged — as the
// shovel of the README gives back a dead-letter queue. It tells how many it moved.
func (b Broker) Return(t testing.TB, from, to string) int {
	t.Helper()
	ch := b.admin(t)
	for n := 0; ; n++ {
		d, ok, err := ch.Get(from, false)
		if err != nil {
			t.Fatalf("return from %s: %v", from, err)
		}
		if !ok {
			return n
		}
		b.Put(t, "", to, amqp.Publishing{
			Headers: d.Headers, ContentType: d.ContentType, ContentEncoding: d.ContentEncoding, DeliveryMode: d.DeliveryMode,
			Priority: d.Priority, CorrelationId: d.CorrelationId, ReplyTo: d.ReplyTo, MessageId: d.MessageId,
			Timestamp: d.Timestamp, Type: d.Type, AppId: d.AppId, Body: d.Body,
		})
		if err := d.Ack(false); err != nil {
			t.Fatalf("return from %s: %v", from, err)
		}
	}
}

// Bindings are the routing keys the queue is bound with to the exchange.
func (b Broker) Bindings(t testing.TB, exchange, queue string) []string {
	t.Helper()
	var out []struct {
		RoutingKey string `json:"routing_key"`
	}
	status := b.Management(t, b.AdminUser, b.AdminPassword,
		"/api/bindings/%2F/e/"+url.PathEscape(exchange)+"/q/"+url.PathEscape(queue), &out)
	if status != http.StatusOK {
		t.Fatalf("bindings of %s: status %d", queue, status)
	}
	keys := make([]string, 0, len(out))
	for _, o := range out {
		keys = append(keys, o.RoutingKey)
	}
	return keys
}

// Management sends GET path to the HTTP API as the user and decodes the answer into out (nil: ignore); it returns
// the status.
func (b Broker) Management(t testing.TB, user, password, path string, out any) int {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, strings.TrimSuffix(b.ManagementURL, "/")+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.URL.RawPath = path
	req.SetBasicAuth(user, password)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("management API: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if out != nil && resp.StatusCode == http.StatusOK {
		if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
			t.Fatalf("management API %s: %v", path, err)
		}
	}
	return resp.StatusCode
}

// Dial connects as the service with the test password directly with AMQP (not through the messaging package).
func (b Broker) Dial(t testing.TB, service string) *amqp.Connection {
	t.Helper()
	u, _ := url.Parse(b.URL)
	u.User = url.UserPassword(service, Password(service))
	conn, err := amqp.Dial(u.String())
	if err != nil {
		t.Fatalf("given: %s connects: %v", service, err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

// --- logs ------------------------------------------------------------------------------------------------------

// Logs collects the log lines (log contract) of the clients of a test.
type Logs struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

// Logger is a logger of the service that writes into the collection.
func (l *Logs) Logger(service string) *slog.Logger {
	return observability.NewLogger(l, observability.Service{Name: service, Version: "test", Environment: "test"})
}

func (l *Logs) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

// String is everything logged so far.
func (l *Logs) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}

// Line is a log line: its fields and its text.
type Line struct {
	Fields map[string]any
	Raw    string
}

// Lines are the log lines so far.
func (l *Logs) Lines() []Line {
	var out []Line
	for _, raw := range strings.Split(strings.TrimSpace(l.String()), "\n") {
		if raw == "" {
			continue
		}
		var fields map[string]any
		_ = json.Unmarshal([]byte(raw), &fields)
		out = append(out, Line{Fields: fields, Raw: raw})
	}
	return out
}

// Count is the number of lines that match.
func (l *Logs) Count(match func(Line) bool) int {
	n := 0
	for _, line := range l.Lines() {
		if match(line) {
			n++
		}
	}
	return n
}

// Event matches the lines of the event name.
func Event(name string) func(Line) bool {
	return func(l Line) bool { return l.Fields["event.name"] == name }
}

// Errors matches the error lines of the service.
func Errors(service string) func(Line) bool {
	return func(l Line) bool { return l.Fields["severity_text"] == "ERROR" && l.Fields["service.name"] == service }
}

// Naming matches the lines whose text contains every one of the words.
func Naming(words ...string) func(Line) bool {
	return func(l Line) bool {
		for _, w := range words {
			if !strings.Contains(l.Raw, w) {
				return false
			}
		}
		return true
	}
}

// --- traces ----------------------------------------------------------------------------------------------------

// recordingProvider is the tracer provider of every RecordSpans in the test binary. It is installed once: a tracer a
// package took before (otel.Tracer in a variable) stays with the first provider it meets.
var recordingProvider = sync.OnceValue(func() *sdktrace.TracerProvider {
	provider := sdktrace.NewTracerProvider()
	otel.SetTracerProvider(provider)
	otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(propagation.TraceContext{}, propagation.Baggage{}))
	return provider
})

// RecordSpans records every span until the end of the test; from the first call on, the test binary has a tracer
// provider and the W3C propagator.
func RecordSpans(t testing.TB) (*tracetest.SpanRecorder, trace.Tracer) {
	t.Helper()
	recorder, provider := tracetest.NewSpanRecorder(), recordingProvider()
	provider.RegisterSpanProcessor(recorder)
	t.Cleanup(func() { provider.UnregisterSpanProcessor(recorder) })
	return recorder, provider.Tracer("test")
}

// SpanAttribute is the value of the attribute of the span as text, "" without it.
func SpanAttribute(span sdktrace.ReadOnlySpan, key string) string {
	for _, a := range span.Attributes() {
		if string(a.Key) == key {
			return a.Value.String()
		}
	}
	return ""
}

// --- recorder --------------------------------------------------------------------------------------------------

// Received is one call of a recording handler.
type Received struct {
	Delivery messaging.Delivery
	TraceID  string
	At       time.Time
	// User is who caused the event, as the handler reads it (messaging.UserFrom); HasUser is false if it names none.
	User    messaging.User
	HasUser bool
}

// Recorder records the calls of its handler.
type Recorder struct {
	mu    sync.Mutex
	calls []Received
}

// Handler records each call, then answers with fail (nil: success).
func (r *Recorder) Handler(fail func(messaging.Delivery) error) messaging.Handler {
	return func(ctx context.Context, d messaging.Delivery) error {
		r.Record(ctx, d)
		if fail == nil {
			return nil
		}
		return fail(d)
	}
}

// Record records a call.
func (r *Recorder) Record(ctx context.Context, d messaging.Delivery) {
	r.mu.Lock()
	defer r.mu.Unlock()
	user, hasUser := messaging.UserFrom(ctx)
	r.calls = append(r.calls, Received{Delivery: d, TraceID: trace.SpanContextFromContext(ctx).TraceID().String(), At: time.Now(),
		User: user, HasUser: hasUser})
}

// Calls are the calls so far.
func (r *Recorder) Calls() []Received {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]Received(nil), r.calls...)
}

// Of are the calls of the event ID.
func (r *Recorder) Of(id string) []Received {
	var out []Received
	for _, c := range r.Calls() {
		if c.Delivery.ID == id {
			out = append(out, c)
		}
	}
	return out
}

// IDs counts the calls per event ID.
func (r *Recorder) IDs() map[string]int {
	out := map[string]int{}
	for _, c := range r.Calls() {
		out[c.Delivery.ID]++
	}
	return out
}
