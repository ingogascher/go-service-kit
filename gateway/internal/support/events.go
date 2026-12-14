package support

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// EventStreamFake stands in for a service behind the gateway with two kinds of answers: a path ending in /stream is
// answered as an event stream (text/event-stream) — a keep-alive comment at once, after Silence a message (none if
// Silence is 0), then held open until the request ends; a path ending in /slow is answered 200 after Slow.
type EventStreamFake struct {
	Server  *httptest.Server
	Silence time.Duration
	Slow    time.Duration

	quit   chan struct{}
	mu     sync.Mutex
	sentAt time.Time
	slow   int
}

// NewEventStreamFake starts the fake; it stops with the test.
func NewEventStreamFake(t *testing.T, silence, slow time.Duration) *EventStreamFake {
	t.Helper()
	f := &EventStreamFake{Silence: silence, Slow: slow, quit: make(chan struct{})}
	f.Server = httptest.NewServer(f)
	t.Cleanup(f.Server.Close)
	t.Cleanup(func() { close(f.quit) })
	return f
}

// SentAt is when the fake sent the message of the stream (zero: not yet).
func (f *EventStreamFake) SentAt() time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.sentAt
}

// SlowRequests is the number of requests to /slow that reached the fake.
func (f *EventStreamFake) SlowRequests() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.slow
}

// ServeHTTP answers after the path.
func (f *EventStreamFake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case strings.HasSuffix(r.URL.Path, "/stream"):
		f.stream(w, r)
	case strings.HasSuffix(r.URL.Path, "/slow"):
		f.mu.Lock()
		f.slow++
		f.mu.Unlock()
		select {
		case <-time.After(f.Slow):
			writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
		case <-r.Context().Done():
		case <-f.quit:
		}
	default:
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not_found"})
	}
}

func (f *EventStreamFake) stream(w http.ResponseWriter, r *http.Request) {
	rc := http.NewResponseController(w)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(": hallo\n\n"))
	_ = rc.Flush()
	if f.Silence > 0 {
		select {
		case <-time.After(f.Silence):
		case <-r.Context().Done():
			return
		case <-f.quit:
			return
		}
		f.mu.Lock()
		f.sentAt = time.Now()
		f.mu.Unlock()
		_, _ = w.Write([]byte("event: x.y.v1\ndata: {\"x\":1}\n\n"))
		_ = rc.Flush()
	}
	select {
	case <-r.Context().Done():
	case <-f.quit:
	}
}
