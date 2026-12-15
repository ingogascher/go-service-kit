// Package live is the live channel of a project: signed-in browsers open a channel (Server-Sent Events) and get the
// events the project names as live events — each only for the roles it names — as soon as they arrive. The channel
// sends a keep-alive comment right after opening and every 25 s without a message, ends when the token it was opened
// with expires, when its connection leaves more than 64 messages pending, and when the server of the module stops.
// Events from before the start reach no channel. The service runs in one instance: several would share the deliveries
// of the queue and every browser would see only a part.
package live

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/ingogascher/go-service-kit/jsonhttp"
	"github.com/ingogascher/go-service-kit/messaging"
	"github.com/ingogascher/go-service-kit/tokencheck"
)

const (
	// KeepAliveInterval is the longest time a channel goes without a line: below the read timeout of usual proxies
	// (nginx 60 s); a browser that went away is noticed at the next line.
	KeepAliveInterval = 25 * time.Second
	// MaxPending is how many messages a channel may hold that its connection has not taken yet; one more ends it.
	MaxPending = 64
)

// Events are the live events of a project: per event name the roles that see it.
type Events map[string][]tokencheck.Role

// EventsVariable is the setting of the live events: LIVE_EVENTS.
const EventsVariable = "LIVE_EVENTS"

// EventsFromEnv reads the live events from LIVE_EVENTS: entries "<event>=<role>,<role>" separated by ";", e.g.
// "auth.user_changed.v1=admin; konto.angelegt.v1=admin,user". Empty: no live event. An entry without "=" or an event
// named twice is an error naming it; roles are checked by New.
func EventsFromEnv(getenv func(string) string) (Events, error) {
	events := Events{}
	for _, entry := range strings.Split(getenv(EventsVariable), ";") {
		if entry = strings.TrimSpace(entry); entry == "" {
			continue
		}
		name, roles, found := strings.Cut(entry, "=")
		name = strings.TrimSpace(name)
		if !found || name == "" {
			return nil, fmt.Errorf("%s: entry %q is not <event>=<role>,<role>", EventsVariable, entry)
		}
		if _, twice := events[name]; twice {
			return nil, fmt.Errorf("%s: event %s named twice", EventsVariable, name)
		}
		events[name] = nil
		for _, role := range strings.Split(roles, ",") {
			if role = strings.TrimSpace(role); role != "" {
				events[name] = append(events[name], tokencheck.Role(role))
			}
		}
	}
	return events, nil
}

// Clock is the time of the hub: now and a channel that receives once after a duration.
type Clock interface {
	Now() time.Time
	After(d time.Duration) <-chan time.Time
}

// systemClock is the clock of the system.
type systemClock struct{}

func (systemClock) Now() time.Time                         { return time.Now() }
func (systemClock) After(d time.Duration) <-chan time.Time { return time.After(d) }

// Config of the hub.
type Config struct {
	// Events are the live events with their roles.
	Events Events
	// Roles is the role set of the project (nil: admin, user, guest); every role of an event must be in it.
	Roles []tokencheck.Role
	// Clock is the time of the hub (nil: the system clock).
	Clock Clock
	// Logger writes the log lines of the hub (nil: none). They never carry the content of an event.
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
	events Events
	clock  Clock
	logger *slog.Logger
	// startedAt is the start rounded down to the second: the time of an event has seconds only.
	startedAt time.Time

	mu       sync.Mutex
	channels map[*channel]struct{}
}

// CheckEvents checks the roles of the live events against the role set (nil: admin, user, guest): a live event
// without a role or with a role outside the role set is an error naming the event or the role.
func CheckEvents(events Events, roles []tokencheck.Role) error {
	set := roles
	if len(set) == 0 {
		set = tokencheck.AllRoles
	}
	for _, name := range eventNames(events) {
		named := events[name]
		if len(named) == 0 {
			return fmt.Errorf("live: live event %s names no role", name)
		}
		for _, role := range named {
			if !tokencheck.InSet(role, set) {
				return fmt.Errorf("live: live event %s names role %q, which is not in the role set", name, role)
			}
		}
	}
	return nil
}

// New builds the hub; its start is now. A live event without a role or with a role outside the role set is an error
// naming the event or the role: the service does not start.
func New(cfg Config) (*Hub, error) {
	if err := CheckEvents(cfg.Events, cfg.Roles); err != nil {
		return nil, err
	}
	h := &Hub{events: cfg.Events, clock: cfg.Clock, logger: cfg.Logger, channels: map[*channel]struct{}{}}
	if h.clock == nil {
		h.clock = systemClock{}
	}
	if h.logger == nil {
		h.logger = slog.New(slog.DiscardHandler)
	}
	h.startedAt = h.clock.Now().Truncate(time.Second)
	return h, nil
}

// eventNames are the names of the events, sorted.
func eventNames(events Events) []string {
	names := make([]string, 0, len(events))
	for name := range events {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// Start checks that the service receives every live event (its queue after the registry), then subscribes them; a
// live event without a queue is an error naming the event: the service does not start.
func (h *Hub) Start(ctx context.Context, r Receiver) error {
	names := eventNames(h.events)
	for _, name := range names {
		if err := r.CheckQueue(ctx, name); err != nil {
			return fmt.Errorf("live: live event %s: %w", name, err)
		}
	}
	for _, name := range names {
		r.Subscribe(name, h.deliverer(name))
	}
	return nil
}

// deliverer hands the deliveries of the subscribed live event to the open channels of its roles. Event and roles are
// the subscribed ones: the type a sender gave its delivery decides neither. A body that is no JSON is unreadable
// (messaging.ErrUnreadable); an event from before the start of the hub reaches no channel.
func (h *Hub) deliverer(event string) messaging.Handler {
	roles := h.events[event]
	return func(ctx context.Context, d messaging.Delivery) error {
		var data bytes.Buffer
		if json.Compact(&data, d.Body) != nil {
			return fmt.Errorf("%w: content of %s is no JSON", messaging.ErrUnreadable, event)
		}
		if d.Name != event {
			h.logger.WarnContext(ctx, "live event arrived with another type; sent as the subscribed one",
				"event.name", "live.type_mismatch", "subscribed", event)
		}
		if d.OccurredAt.Before(h.startedAt) {
			return nil
		}
		m := message{event: event, data: data.Bytes()}
		h.mu.Lock()
		defer h.mu.Unlock()
		for c := range h.channels {
			if slices.Contains(roles, c.role) {
				c.offer(m)
			}
		}
		return nil
	}
}

// errEnded is the error of a write after the end of its channel.
var errEnded = errors.New("live: channel ended")

// ServeHTTP opens a live channel for the identity of the request (tokencheck.RequireRoles or tokencheck.Register in
// front of it; without one: 401) and sends its messages until it ends.
func (h *Hub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	id, ok := tokencheck.IdentityFrom(r.Context())
	if !ok {
		jsonhttp.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	c := newChannel(id.Role, w)
	expired := h.clock.After(id.ExpiresAt.Sub(h.clock.Now()))
	keepAlive := h.clock.After(KeepAliveInterval)
	h.add(c)
	defer h.remove(r.Context(), c)
	go c.guard(r.Context(), expired)
	header := w.Header()
	header.Set("Content-Type", "text/event-stream")
	header.Set("Cache-Control", "no-cache")
	header.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	if c.send(": live\n\n") != nil {
		return
	}
	for {
		var err error
		select {
		case m := <-c.queue:
			keepAlive = h.clock.After(KeepAliveInterval)
			err = c.send(m.frame())
			c.taken()
		case <-keepAlive:
			keepAlive = h.clock.After(KeepAliveInterval)
			err = c.send(": keep-alive\n\n")
		case <-c.stop:
			return
		}
		if err != nil {
			return
		}
	}
}

func (h *Hub) add(c *channel) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.channels[c] = struct{}{}
}

func (h *Hub) remove(ctx context.Context, c *channel) {
	h.mu.Lock()
	delete(h.channels, c)
	h.mu.Unlock()
	c.finish()
	if c.overflowed() {
		h.logger.WarnContext(ctx, "live channel ended: its connection took no more messages",
			"event.name", "live.channel_overflow", "max_pending", MaxPending)
	}
}

// message is a live event as a message of a channel: its content compacted, so it holds no line break.
type message struct {
	event string
	data  []byte
}

// frame is the message on the wire: the event as type, its content as one data line.
func (m message) frame() string {
	return "event: " + m.event + "\ndata: " + string(m.data) + "\n\n"
}
