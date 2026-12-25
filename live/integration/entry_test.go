//go:build integration

package integration

import (
	"bufio"
	"context"
	"mime"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/ingogascher/go-service-kit/live"
	"github.com/ingogascher/go-service-kit/messaging/messagingtest"
	"github.com/ingogascher/go-service-kit/rabbitmqsetup"
	"github.com/ingogascher/go-service-kit/service/servicetest"
	"github.com/ingogascher/go-service-kit/tokencheck"
)

// arrival bounds the wait for the start of the service and for a message on the channel.
const arrival = 15 * time.Second

// channelRoutes is the route table of the project service: the live channel for every role.
func channelRoutes(hub http.Handler) []tokencheck.Route {
	return []tokencheck.Route{{Pattern: "GET /live/events", Roles: tokencheck.AllRoles, Handler: hub}}
}

// channelResponse is the answer of the live channel; its body is closed when the test ends.
type channelResponse struct{ *http.Response }

// openChannel opens the live channel at the address with the token; the response ends with the test.
func openChannel(t *testing.T, address, token string) channelResponse {
	t.Helper()
	r, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+address+"/live/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	tokencheck.SetBearer(r, token)
	resp, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatalf("open the live channel: %v", err)
	}
	t.Cleanup(func() { _ = resp.Body.Close() })
	return channelResponse{resp}
}

// messageArrives reads the channel until a message of the event comes (true) or the wait passes (false).
func messageArrives(resp channelResponse, event string) bool {
	found := make(chan bool, 1)
	go func() {
		lines := bufio.NewScanner(resp.Body)
		for lines.Scan() {
			if strings.TrimSpace(lines.Text()) == "event: "+event {
				found <- true
				return
			}
		}
		found <- false
	}()
	select {
	case ok := <-found:
		return ok
	case <-time.After(arrival):
		return false
	}
}

// 023 TC-006 (row 1) — the entry of the live service starts a project service that names only role set and route
// table: the channel with an admin token answers 200 text/event-stream, a published live event arrives as a message
// (S-006, S-014).
func TestTC023_006_EntryStartsTheLiveService(t *testing.T) {
	// given: the disposable broker set up from a registry that names the service as consumer of the live event; a
	// project service with the role set admin, user, guest and the live channel for every role; a valid environment
	// with the stand-in auth service and the live event for admin
	b := messagingtest.FromEnv(t)
	p := messagingtest.Prefix("t023-006")
	name, event := p+"live", p+"a.b.v1"
	b.Setup(t, rabbitmqsetup.Registry{Events: map[string]rabbitmqsetup.Entry{
		event: {Publisher: p + "absender", Consumers: []string{name}},
	}})
	address := servicetest.FreeAddress(t)
	env := servicetest.Standard(servicetest.AuthService(t).URL).
		With("OTEL_SERVICE_NAME", name).With("RABBITMQ_URL", b.URL).With("RABBITMQ_USER", name).
		With("RABBITMQ_PASSWORD", messagingtest.Password(name)).
		With(live.EventsVariable, event+"=admin").With("LISTEN_ADDRESS", address)
	project := live.Project{Roles: tokencheck.AllRoles, Routes: channelRoutes}
	logs := &messagingtest.Logs{}
	ctx, cancel := context.WithCancel(t.Context())
	ended := make(chan error, 1)
	t.Cleanup(func() {
		cancel()
		if err := <-ended; err != nil {
			t.Logf("live service ended with: %v", err)
		}
	})

	// when
	go func() { ended <- live.Run(ctx, env.Getenv, logs, project) }()

	// then
	if !servicetest.Healthy(address, arrival) {
		t.Fatalf("service not started (health not 200); logs:\n%s", logs.String())
	}
	resp := openChannel(t, address, servicetest.Token(tokencheck.RoleAdmin, "auth-service"))
	mediaType, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if resp.StatusCode != http.StatusOK || mediaType != "text/event-stream" {
		t.Fatalf("channel with an admin token: %d %q, want 200 text/event-stream", resp.StatusCode, mediaType)
	}
	publisher := messagingtest.Connect(t, b.Config(p+"absender", "", logs), logs)
	if err := publisher.Publish(t.Context(), messagingtest.NewEvent(event, "k-1")); err != nil {
		t.Fatalf("publish the live event: %v", err)
	}
	if !messageArrives(resp, event) {
		t.Errorf("no message %s on the channel; logs:\n%s", event, logs.String())
	}
}
