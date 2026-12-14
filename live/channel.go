package live

import (
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/ingogascher/go-service-kit/tokencheck"
)

// channel is one open live channel: the role of its token, the messages its connection has not taken yet.
type channel struct {
	role  tokencheck.Role
	w     http.ResponseWriter
	rc    *http.ResponseController
	queue chan message
	// ended is closed when the channel ends because its connection took no more messages.
	ended chan struct{}

	mu sync.Mutex
	// pending counts the messages offered and not yet fully written (the one being written included).
	pending  int
	over     bool
	finished bool
}

func newChannel(role tokencheck.Role, w http.ResponseWriter) *channel {
	return &channel{role: role, w: w, rc: http.NewResponseController(w), queue: make(chan message, MaxPending),
		ended: make(chan struct{})}
}

// offer queues the message; with MaxPending messages pending already the channel ends instead: a write that hangs
// on its connection is broken off (write deadline now), so the handler can return.
func (c *channel) offer(m message) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.over || c.finished {
		return
	}
	if c.pending >= MaxPending {
		c.over = true
		close(c.ended)
		_ = c.rc.SetWriteDeadline(time.Now())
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

// finish marks the handler as returned: nothing touches its writer any more.
func (c *channel) finish() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.finished = true
}

// send writes the text and flushes it to the connection.
func (c *channel) send(text string) error {
	if _, err := io.WriteString(c.w, text); err != nil {
		return err
	}
	return c.rc.Flush()
}
