// Package live is the live channel of a project: signed-in browsers open a channel (Server-Sent Events) and get the
// events the project names as live events — each only for the roles it names — as soon as they arrive. The channel
// sends a keep-alive comment right after opening and every 25 s without a message, ends when the token it was opened
// with expires, when the connection takes no more than 64 pending messages, and when the server of the module stops.
// Events from before the start reach no channel. The service runs in one instance: several would share the deliveries
// of the queue and every browser would see only a part.
package live

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/ingogascher/go-service-kit/messaging"
	"github.com/ingogascher/go-service-kit/tokencheck"
)

// Events are the live events of a project: per event name the roles that see it.
type Events map[string][]tokencheck.Role

// Clock is the time of the hub: now and a channel that receives once after a duration.
type Clock interface {
	Now() time.Time
	After(d time.Duration) <-chan time.Time
}

// Config of the hub.
type Config struct {
	// Events are the live events with their roles.
	Events Events
	// Roles is the role set of the project (nil: admin, user, guest); every role of an event must be in it.
	Roles []tokencheck.Role
	// Clock is the time of the hub (nil: the system clock).
	Clock Clock
	// Logger writes the log lines of the hub (nil: none).
	Logger *slog.Logger
}

// Receiver is where the hub receives its events: the messaging client of the service.
type Receiver interface {
	// CheckQueue fails if the service has no queue for the event (the registry does not name it as consumer).
	CheckQueue(ctx context.Context, event string) error
	Subscribe(event string, h messaging.Handler)
}

// Hub holds the open live channels and hands them the live events.
type Hub struct {
	cfg Config
}

// New builds the hub. A live event without a role or with a role outside the role set is an error naming the event
// or the role: the service does not start.
func New(cfg Config) (*Hub, error) {
	return &Hub{cfg: cfg}, nil
}

// Start checks that the service receives every live event (its queue after the registry) and subscribes them; a live
// event without a queue is an error naming the event: the service does not start.
func (h *Hub) Start(_ context.Context, _ Receiver) error {
	return nil
}

// Deliver hands a delivery of a live event to the open channels of its roles (a messaging.Handler). A body that is no
// JSON is unreadable (messaging.ErrUnreadable); an event from before the start of the hub reaches no channel.
func (h *Hub) Deliver(_ context.Context, _ messaging.Delivery) error {
	return nil
}

// ServeHTTP opens a live channel for the identity of the request (tokencheck.RequireRoles or tokencheck.Register in
// front of it); without one: 401.
func (h *Hub) ServeHTTP(_ http.ResponseWriter, _ *http.Request) {}
