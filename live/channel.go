package live

import (
	"context"
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/ingogascher/go-service-kit/server"
	"github.com/ingogascher/go-service-kit/tokencheck"
)

// channel is one open live channel: the role of its token, the messages its connection has not taken yet.
type channel struct {
	role  tokencheck.Role
	w     http.ResponseWriter
	rc    *http.ResponseController
	queue chan message
	// stop is closed when the channel must end: token expired, server stopping, client gone, backlog too big, or the
	// handler returned.
	stop chan struct{}

	mu sync.Mutex
	// pending counts the messages offered and not yet fully written (the one being written included).
	pending int
	// writing is true while the handler writes to the connection.
	writing  bool
	stopped  bool
	overflow bool
	finished bool
}

func newChannel(role tokencheck.Role, w http.ResponseWriter) *channel {
	return &channel{role: role, w: w, rc: http.NewResponseController(w), queue: make(chan message, MaxPending),
		stop: make(chan struct{})}
}

// guard ends the channel when its token expires, the server stops or the client goes — also while the handler hangs in
// a write on a connection that takes nothing more. It returns when the channel ends.
func (c *channel) guard(ctx context.Context, expired <-chan time.Time) {
	select {
	case <-expired:
	case <-server.Stopping(ctx):
	case <-ctx.Done():
	case <-c.stop:
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.end()
}

// end closes stop; a write that hangs on its connection is broken off (write deadline now), so the handler can return.
// Only while the handler writes: an idle channel ends at its next turn, and its answer is completed. Call with mu held.
func (c *channel) end() {
	if c.stopped {
		return
	}
	c.stopped = true
	close(c.stop)
	if c.writing && !c.finished {
		_ = c.rc.SetWriteDeadline(time.Now())
	}
}

// offer queues the message; with MaxPending messages pending already the channel ends instead.
func (c *channel) offer(m message) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.stopped {
		return
	}
	if c.pending >= MaxPending {
		c.overflow = true
		c.end()
		return
	}
	c.pending++
	c.queue <- m
}

// taken counts a message as written.
func (c *channel) taken() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.pending--
}

// overflowed tells whether the channel ended because its connection took no more messages.
func (c *channel) overflowed() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.overflow
}

// finish marks the handler as returned: nothing touches its writer any more, the guard returns.
func (c *channel) finish() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.end()
	c.finished = true
}

// send writes the text and flushes it to the connection; after the end of the channel it writes nothing.
func (c *channel) send(text string) error {
	c.mu.Lock()
	if c.stopped {
		c.mu.Unlock()
		return errEnded
	}
	c.writing = true
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		c.writing = false
		c.mu.Unlock()
	}()
	if _, err := io.WriteString(c.w, text); err != nil {
		return err
	}
	return c.rc.Flush()
}
