package live_test

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ingogascher/go-service-kit/live"
	"github.com/ingogascher/go-service-kit/messaging"
	"github.com/ingogascher/go-service-kit/tokencheck"
	"github.com/ingogascher/go-service-kit/tokencheck/tokentest"
)

// eventAB is the live event of the tests.
const eventAB = "a.b.v1"

// eventCD is the second live event of the tests.
const eventCD = "c.d.v1"

// wait is how long a test waits for something that should come (a message, the end of a channel).
const wait = time.Second

// quiet is how long a test listens to make sure nothing comes.
const quiet = 300 * time.Millisecond

// noon is the start of the hub in the tests: 12:00:00 (tokentest.Now).
var noon = tokentest.Now

// fakeClock is the clock of the hub in the tests: it moves only with Advance.
type fakeClock struct {
	mu      sync.Mutex
	now     time.Time
	waiters []waiter
}

type waiter struct {
	at time.Time
	ch chan time.Time
}

func newClock(start time.Time) *fakeClock { return &fakeClock{now: start} }

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) After(d time.Duration) <-chan time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	ch := make(chan time.Time, 1)
	if d <= 0 {
		ch <- c.now
		return ch
	}
	c.waiters = append(c.waiters, waiter{at: c.now.Add(d), ch: ch})
	return ch
}

// Advance moves the clock and fires every waiter that is due.
func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
	rest := c.waiters[:0]
	for _, w := range c.waiters {
		if w.at.After(c.now) {
			rest = append(rest, w)
			continue
		}
		w.ch <- c.now
	}
	c.waiters = rest
}

// verifier checks the tokens of tokentest (key K1) on the clock.
func verifier(t *testing.T, clock live.Clock) *tokencheck.Verifier {
	t.Helper()
	v := tokencheck.NewVerifier(tokentest.NewSource(tokentest.K1), tokencheck.Config{Issuer: tokentest.Issuer, Now: clock.Now})
	if err := v.LoadKeys(t.Context()); err != nil {
		t.Fatalf("given: keys not loaded: %v", err)
	}
	return v
}

// subscriber is the messaging client of the hub in the tests: it has a queue for every event and keeps the handler
// each event was subscribed with.
type subscriber struct {
	mu       sync.Mutex
	handlers map[string]messaging.Handler
}

func (s *subscriber) CheckQueue(context.Context, string) error { return nil }

func (s *subscriber) Subscribe(event string, h messaging.Handler) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.handlers[event] = h
}

// subscriptions are the subscribers of the started hubs.
var subscriptions sync.Map // *live.Hub → *subscriber

// newHub sets the hub up with the live events on the clock (role set of tokentest: admin, user, guest) and starts it
// on a subscriber of the test.
func newHub(t *testing.T, clock live.Clock, events live.Events) *live.Hub {
	t.Helper()
	hub, err := live.New(live.Config{Events: events, Clock: clock})
	if err != nil {
		t.Fatalf("given: hub not set up: %v", err)
	}
	s := &subscriber{handlers: map[string]messaging.Handler{}}
	if err := hub.Start(t.Context(), s); err != nil {
		t.Fatalf("given: hub not started: %v", err)
	}
	subscriptions.Store(hub, s)
	return hub
}

// userOf is the standard user of the role.
func userOf(role tokencheck.Role) (tokentest.User, string) {
	switch role {
	case tokencheck.RoleAdmin:
		return tokentest.Admin, tokentest.AdminSession
	case tokencheck.RoleGuest:
		return tokentest.Gast, tokentest.GastSession
	}
	return tokentest.Anna, tokentest.AnnaSession
}

// tokenOf is a valid token of the role that expires after the given time from now on the clock.
func tokenOf(clock live.Clock, role tokencheck.Role, expiresIn time.Duration) string {
	u, session := userOf(role)
	return tokentest.Sign(tokentest.K1, tokentest.For(u, session).IssuedAt(clock.Now().Add(expiresIn-tokentest.TokenTTL)))
}

// frame is one frame of an event stream: a comment (keep-alive) or a message with type and data.
type frame struct {
	comment bool
	event   string
	data    string
	// other counts the lines of a message that are neither type nor data (nor a comment).
	other int
}

// messages are the frames that are messages.
func messages(frames []frame) []frame {
	var out []frame
	for _, f := range frames {
		if !f.comment {
			out = append(out, f)
		}
	}
	return out
}

// comments counts the frames that are comments.
func comments(frames []frame) int {
	n := 0
	for _, f := range frames {
		if f.comment {
			n++
		}
	}
	return n
}

// parseFrame reads one frame (its lines without the blank line that ends it) as a browser does: CRLF, LF and a single
// CR each end a line; several data lines are joined with LF.
func parseFrame(raw string) frame {
	var f frame
	f.comment = true
	var data []string
	for _, line := range strings.Split(strings.ReplaceAll(strings.ReplaceAll(raw, "\r\n", "\n"), "\r", "\n"), "\n") {
		switch {
		case strings.HasPrefix(line, ":"):
		case strings.HasPrefix(line, "event:"):
			f.comment = false
			f.event = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
		case strings.HasPrefix(line, "data:"):
			f.comment = false
			data = append(data, strings.TrimPrefix(strings.TrimPrefix(line, "data:"), " "))
		case line != "":
			f.comment = false
			f.other++
		}
	}
	f.data = strings.Join(data, "\n")
	return f
}

// channel is a live channel opened in the tests: the handler runs on a writer of the test that splits what it gets
// into frames; it can stop taking writes (block) like a connection that takes nothing more.
type channel struct {
	mu       sync.Mutex
	header   http.Header
	status   int
	pending  bytes.Buffer
	frames   []frame
	arrived  chan struct{}
	blocked  bool
	deadline chan struct{}
	done     chan struct{}
}

// open opens a live channel with the token ("" none) on the hub, behind the token check of the module.
func open(t *testing.T, hub *live.Hub, v *tokencheck.Verifier, token string) *channel {
	t.Helper()
	c := &channel{header: http.Header{}, arrived: make(chan struct{}, 1), deadline: make(chan struct{}), done: make(chan struct{})}
	r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/live/events", nil)
	if token != "" {
		tokencheck.AddCookie(r, token)
	}
	handler := tokencheck.RequireRoles(v, tokencheck.AllRoles...)(hub)
	go func() {
		defer close(c.done)
		handler.ServeHTTP(c, r)
	}()
	t.Cleanup(func() { c.unblock() })
	return c
}

func (c *channel) Header() http.Header { return c.header }

func (c *channel) WriteHeader(status int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.status == 0 {
		c.status = status
	}
}

func (c *channel) Write(p []byte) (int, error) {
	c.mu.Lock()
	if c.status == 0 {
		c.status = http.StatusOK
	}
	blocked := c.blocked
	c.mu.Unlock()
	if blocked {
		<-c.deadline
		return 0, os.ErrDeadlineExceeded
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.pending.Write(p)
	for {
		raw, rest, found := strings.Cut(c.pending.String(), "\n\n")
		if !found {
			break
		}
		c.frames = append(c.frames, parseFrame(raw))
		c.pending.Reset()
		c.pending.WriteString(rest)
	}
	select {
	case c.arrived <- struct{}{}:
	default:
	}
	return len(p), nil
}

func (c *channel) Flush() {}

// SetWriteDeadline lets a blocked write fail (a deadline that has passed), as on a connection.
func (c *channel) SetWriteDeadline(t time.Time) error {
	if !t.IsZero() && !t.After(time.Now()) {
		c.unblock()
	}
	return nil
}

func (c *channel) unblock() {
	c.mu.Lock()
	defer c.mu.Unlock()
	select {
	case <-c.deadline:
	default:
		close(c.deadline)
	}
}

// block lets every further write wait (the connection takes nothing more).
func (c *channel) block() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.blocked = true
}

// received are the frames so far.
func (c *channel) received() []frame {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]frame(nil), c.frames...)
}

// waitFrames waits until the channel has at least n frames or the timeout passes; it returns the frames so far.
func (c *channel) waitFrames(n int, timeout time.Duration) []frame {
	deadline := time.After(timeout)
	for {
		if got := c.received(); len(got) >= n {
			return got
		}
		select {
		case <-c.arrived:
		case <-c.done:
			return c.received()
		case <-deadline:
			return c.received()
		}
	}
}

// waitMessages waits until the channel has at least n messages or the timeout passes; it returns the messages.
func (c *channel) waitMessages(n int, timeout time.Duration) []frame {
	deadline := time.After(timeout)
	for {
		if got := messages(c.received()); len(got) >= n {
			return got
		}
		select {
		case <-c.arrived:
		case <-c.done:
			return messages(c.received())
		case <-deadline:
			return messages(c.received())
		}
	}
}

// ended tells whether the handler of the channel returned within the timeout.
func (c *channel) ended(timeout time.Duration) bool {
	select {
	case <-c.done:
		return true
	default:
	}
	select {
	case <-c.done:
		return true
	case <-time.After(timeout):
		return false
	}
}

// answer is the status of the answer (0: none yet).
func (c *channel) answer() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.status
}

// delivery is a delivery of the event with the body, come about at the time.
func delivery(name, body string, occurred time.Time) messaging.Delivery {
	return messaging.Delivery{ID: "e-" + body, Name: name, OccurredAt: occurred, Attempt: 1, Body: []byte(body)}
}

// deliver hands the delivery to the hub on the subscription of its event.
func deliver(hub *live.Hub, d messaging.Delivery) error {
	return deliverOn(hub, d.Name, d)
}

// deliverOn hands the delivery to the hub as it arrives on the subscription of the event — whatever type its sender
// gave it.
func deliverOn(hub *live.Hub, event string, d messaging.Delivery) error {
	s, _ := subscriptions.Load(hub)
	sub := s.(*subscriber)
	sub.mu.Lock()
	h, ok := sub.handlers[event]
	sub.mu.Unlock()
	if !ok {
		return fmt.Errorf("no subscription of %s", event)
	}
	return h(context.Background(), d)
}
