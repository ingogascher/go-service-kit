//go:build integration

package integration

import (
	"context"
	"testing"
	"time"

	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
	"gorm.io/gorm"

	"github.com/ingogascher/go-service-kit/database/databasetest"
	"github.com/ingogascher/go-service-kit/messaging"
	"github.com/ingogascher/go-service-kit/messaging/messagingtest"
)

// 057 TC-009 — an event in the trace from sending to receiving: every receiver, also at a retry, names the sender and
// stands under the sending, in the trace of the request the event came about in (S-020, S-021).
func TestTC057_009_EventInTheTraceFromSendingToReceiving(t *testing.T) {
	b := messagingtest.FromEnv(t)
	spans, tracer := messagingtest.RecordSpans(t)
	cases := []struct {
		name      string
		inRequest bool
	}{
		{"from the outbox, came about in a request", true},
		{"came about without a request", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: konto with its outbox; two receivers, mahnung fails at its first attempt; the event of the case is stored
			p := messagingtest.Prefix("t057")
			b.Setup(t, messagingtest.TestRegistry(p))
			logs := &messagingtest.Logs{}
			event := p + "konto.angelegt.v1"
			cfg := b.Config(p+"mahnung", "", logs)
			cfg.Retry = messaging.RetryPlan{First: 200 * time.Millisecond, Attempts: 5}
			subscribeWith(t, cfg, event, logs, func(_ context.Context, d messaging.Delivery) error {
				if d.Attempt == 1 {
					return errFirstAttempt
				}
				return nil
			})
			subscribe(t, b, p+"statistik", event, logs, func(context.Context, messaging.Delivery) error { return nil })
			db := outboxDatabase(t)
			outbox := messaging.NewOutbox(db, messagingtest.Connect(t, b.Config(p+"konto", "", logs), logs))
			ctx, request := t.Context(), trace.SpanContext{}
			if tc.inRequest {
				var span trace.Span
				ctx, span = tracer.Start(ctx, "anfrage")
				request = span.SpanContext()
				span.End()
			}
			id := storeEvent(ctx, t, db, outbox, event)

			// when: the outbox sends it and both receivers process it (mahnung twice)
			runOutbox(t, outbox)
			messagingtest.Eventually(wait, func() bool { return len(spansOf(spans, id, trace.SpanKindConsumer)) >= 3 })

			// then
			sent, received := spansOf(spans, id, trace.SpanKindProducer), spansOf(spans, id, trace.SpanKindConsumer)
			if len(sent) != 1 || len(received) != 3 {
				t.Fatalf("%d entries of sending and %d of receiving, want 1 and 3 (mahnung twice, statistik once)", len(sent), len(received))
			}
			send := sent[0]
			if tc.inRequest && send.SpanContext().TraceID() != request.TraceID() {
				t.Errorf("sending in trace %s, want the trace of the request %s", send.SpanContext().TraceID(), request.TraceID())
			}
			if !tc.inRequest && send.Parent().IsValid() {
				t.Errorf("sending under %s, want a new trace", send.Parent().SpanID())
			}
			for _, r := range received {
				queue := messagingtest.SpanAttribute(r, "messaging.destination.name")
				if r.SpanContext().TraceID() != send.SpanContext().TraceID() || r.Parent().SpanID() != send.SpanContext().SpanID() {
					t.Errorf("%s: receiving is not under the sending", queue)
				}
				if got := messagingtest.SpanAttribute(r, "messaging.sender"); got != p+"konto" {
					t.Errorf("%s: sender %q, want %q", queue, got, p+"konto")
				}
			}
		})
	}
}

// spansOf are the ended spans of the kind about the event.
func spansOf(spans *tracetest.SpanRecorder, eventID string, kind trace.SpanKind) []sdktrace.ReadOnlySpan {
	var out []sdktrace.ReadOnlySpan
	for _, s := range spans.Ended() {
		if s.SpanKind() == kind && messagingtest.SpanAttribute(s, "messaging.message.id") == eventID {
			out = append(out, s)
		}
	}
	return out
}

// outboxDatabase is the disposable database with an empty outbox table.
func outboxDatabase(t *testing.T) *gorm.DB {
	t.Helper()
	db := databasetest.Empty(t, databasetest.URL(t))
	if err := messaging.CreateOutboxTable(db); err != nil {
		t.Fatalf("given: outbox table: %v", err)
	}
	return db
}

// storeEvent stores a new event that came about in ctx in the outbox and returns its ID.
func storeEvent(ctx context.Context, t *testing.T, db *gorm.DB, outbox *messaging.Outbox, name string) string {
	t.Helper()
	e, err := messaging.NewEvent(ctx, name, map[string]string{"konto_id": "k-1"})
	if err == nil {
		err = db.WithContext(ctx).Transaction(func(tx *gorm.DB) error { return outbox.Add(ctx, tx, e) })
	}
	if err != nil {
		t.Fatalf("given: stored event: %v", err)
	}
	return e.ID
}

// runOutbox sends the stored events in the background until the test ends.
func runOutbox(t *testing.T, outbox *messaging.Outbox) {
	t.Helper()
	ctx, stop := context.WithCancel(context.WithoutCancel(t.Context()))
	done := make(chan struct{})
	go func() { defer close(done); outbox.Run(ctx) }()
	t.Cleanup(func() { stop(); <-done })
}
