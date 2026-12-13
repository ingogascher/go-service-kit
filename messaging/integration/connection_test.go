//go:build integration

package integration

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/ingogascher/go-service-kit/messaging"
	"github.com/ingogascher/go-service-kit/messaging/messagingtest"
)

// TC-017 — reconnection (S-017); the request without events while RabbitMQ is away is in the example service.
func TestTC008_017_Reconnection(t *testing.T) {
	b := messagingtest.FromEnv(t)
	type situation struct {
		p        string
		logs     *messagingtest.Logs
		proxy    *messagingtest.Proxy
		konto    *messaging.Client
		mahnung  *messagingtest.Recorder
		event    messaging.Event
		failures int // failed connection attempts before the action
	}
	cases := []struct {
		name string
		act  func(t *testing.T, s *situation) error
		then func(t *testing.T, s *situation, err error)
	}{
		{"wait for two failed attempts, connect again, konto publishes",
			func(t *testing.T, s *situation) error {
				messagingtest.Eventually(wait, func() bool { return s.logs.Count(messagingtest.Errors(s.p+"konto")) >= 2 })
				s.failures = s.logs.Count(messagingtest.Errors(s.p + "konto"))
				connected := s.logs.Count(messagingtest.Event("messaging.connected"))
				s.proxy.Restore()
				messagingtest.Eventually(wait, func() bool {
					return s.logs.Count(messagingtest.Event("messaging.connected")) >= connected+2
				})
				return s.konto.Publish(t.Context(), s.event)
			},
			func(t *testing.T, s *situation, err error) {
				if err != nil {
					t.Fatalf("publish after reconnecting: %v", err)
				}
				messagingtest.Eventually(wait, func() bool { return len(s.mahnung.Of(s.event.ID)) > 0 })
				if len(s.mahnung.Of(s.event.ID)) == 0 {
					t.Error("mahnung did not process the event")
				}
				if s.failures < 2 {
					t.Errorf("%d error lines of konto for its failed attempts, want one per attempt (at least 2):\n%s", s.failures, s.logs.String())
				}
			}},
		{"konto publishes an event without a database change while cut",
			func(t *testing.T, s *situation) error {
				messagingtest.Eventually(wait, func() bool { return s.logs.Count(messagingtest.Errors(s.p+"konto")) >= 1 })
				return s.konto.Publish(t.Context(), s.event)
			},
			func(t *testing.T, s *situation, err error) {
				if err == nil {
					t.Error("publish without connection did not fail")
				}
				if s.logs.Count(messagingtest.Naming(s.event.ID, s.event.Name)) == 0 {
					t.Errorf("no log line names the event and its ID:\n%s", s.logs.String())
				}
			}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: konto and mahnung connected through the proxy; then the connection is cut
			p := messagingtest.Prefix("t017")
			b.Setup(t, messagingtest.TestRegistry(p))
			s := &situation{p: p, logs: &messagingtest.Logs{}, proxy: messagingtest.NewProxy(t, b.URL), mahnung: &messagingtest.Recorder{}}
			name := p + "konto.angelegt.v1"
			s.event = messagingtest.NewEvent(name, "k-1")
			subscribeWith(t, b.Config(p+"mahnung", s.proxy.URL(), s.logs), name, s.logs, s.mahnung.Handler(nil))
			s.konto = messagingtest.Connect(t, b.Config(p+"konto", s.proxy.URL(), s.logs), s.logs)
			s.proxy.Cut()
			time.Sleep(100 * time.Millisecond)

			// when
			err := tc.act(t, s)

			// then
			tc.then(t, s, err)
		})
	}
}

// TC-027 — receiving without a queue (S-017).
func TestTC008_027_ReceivingWithoutAQueue(t *testing.T) {
	// given: the topology of the test registry; statistik connected and subscribed to konto.geloescht.v1, which the
	// registry does not name it a consumer of (its queue is missing)
	b := messagingtest.FromEnv(t)
	p := messagingtest.Prefix("t027")
	b.Setup(t, messagingtest.TestRegistry(p))
	logs := &messagingtest.Logs{}
	missing := messaging.QueueName(p+"statistik", p+"konto.geloescht.v1")
	statistik := subscribe(t, b, p+"statistik", p+"konto.geloescht.v1", logs, func(context.Context, messaging.Delivery) error { return nil })

	// when
	err := statistik.Publish(t.Context(), messagingtest.NewEvent(p+"statistik.berechnet.v1", "s-1"))

	// then
	if err != nil {
		t.Errorf("publish while receiving fails: %v", err)
	}
	failedReceiving := func(l messagingtest.Line) bool {
		return messagingtest.Errors(p+"statistik")(l) && messagingtest.Naming(missing)(l)
	}
	messagingtest.Eventually(wait, func() bool { return logs.Count(failedReceiving) >= 3 })
	var at []time.Time
	for _, l := range logs.Lines() {
		if failedReceiving(l) {
			ts, _ := time.Parse(time.RFC3339Nano, fmt.Sprint(l.Fields["timestamp"]))
			at = append(at, ts)
		}
	}
	if len(at) < 2 {
		t.Fatalf("%d error lines about receiving from %s, want at least two:\n%s", len(at), missing, logs.String())
	}
	for i := 1; i < len(at); i++ {
		if gap := at[i].Sub(at[i-1]); gap < messagingtest.RetryInterval {
			t.Errorf("error line %d about receiving came %v after the one before, want at least %v (the wait between two connection attempts)",
				i+1, gap, messagingtest.RetryInterval)
		}
	}
}
