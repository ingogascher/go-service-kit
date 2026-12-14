//go:build integration

// Package integration tests the live hub against the disposable broker of the dev container.
package integration

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/ingogascher/go-service-kit/live"
	"github.com/ingogascher/go-service-kit/messaging/messagingtest"
	"github.com/ingogascher/go-service-kit/rabbitmqsetup"
	"github.com/ingogascher/go-service-kit/tokencheck"
)

// startWait bounds the start of the hub against the broker.
const startWait = 10 * time.Second

// 019 TC-002 — the service with the hub does not start if the registry does not name it as consumer of a live event;
// the message names the event (S-004).
func TestTC019_002_LiveEventWithoutEntryInTheRegistry(t *testing.T) {
	b := messagingtest.FromEnv(t)
	cases := []struct {
		name      string
		events    func(p string) live.Events
		wantNamed func(p string) string // "": starts
	}{
		{"live events a.b.v1 and c.d.v1",
			func(p string) live.Events {
				return live.Events{p + "a.b.v1": {tokencheck.RoleAdmin}, p + "c.d.v1": {tokencheck.RoleAdmin}}
			},
			func(p string) string { return p + "c.d.v1" }},
		{"live event a.b.v1 only",
			func(p string) live.Events { return live.Events{p + "a.b.v1": {tokencheck.RoleAdmin}} },
			func(string) string { return "" }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: the disposable broker set up from a registry that names the service as consumer of a.b.v1, not of
			// c.d.v1; the hub with the live events of the case; the service connected
			p := messagingtest.Prefix("t019-002")
			service := p + "live"
			b.Setup(t, rabbitmqsetup.Registry{Events: map[string]rabbitmqsetup.Entry{
				p + "a.b.v1": {Publisher: p + "absender", Consumers: []string{service}},
				p + "c.d.v1": {Publisher: p + "absender", Consumers: []string{p + "anderer"}},
			}})
			hub, err := live.New(live.Config{Events: tc.events(p)})
			if err != nil {
				t.Fatalf("given: hub not set up: %v", err)
			}
			logs := &messagingtest.Logs{}
			client := messagingtest.Connect(t, b.Config(service, "", logs), logs)
			ctx, cancel := context.WithTimeout(t.Context(), startWait)
			defer cancel()

			// when
			begin := time.Now()
			err = hub.Start(ctx, client)
			took := time.Since(begin)

			// then
			named := tc.wantNamed(p)
			if named == "" && err != nil {
				t.Fatalf("start failed: %v; want started", err)
			}
			if named != "" && (err == nil || !strings.Contains(err.Error(), named)) {
				t.Fatalf("start result %v; want an error naming %s", err, named)
			}
			if named != "" && (errors.Is(err, context.DeadlineExceeded) || took > 2*time.Second) {
				t.Fatalf("start failed after %v with %v; want a refusal within 2 s, not a timeout", took, err)
			}
		})
	}
}
