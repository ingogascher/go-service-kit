package live_test

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ingogascher/go-service-kit/live"
	"github.com/ingogascher/go-service-kit/server"
	"github.com/ingogascher/go-service-kit/tokencheck"
)

// stopTimeout is the stop timeout of the server of the module.
const stopTimeout = 10 * time.Second

// freeAddress is a local address no one listens on.
func freeAddress(t *testing.T) string {
	t.Helper()
	var lc net.ListenConfig
	l, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := l.Addr().String()
	_ = l.Close()
	return address
}

// streamOver opens a live channel over HTTP with the token and waits for its first keep-alive; it tells whether one
// came (the channel is open) and returns a channel that is closed when the stream ends.
func streamOver(t *testing.T, address, token string) (bool, <-chan struct{}) {
	t.Helper()
	ended := make(chan struct{})
	var resp *http.Response
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		r, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+address+"/live/events", nil)
		tokencheck.AddCookie(r, token)
		var err error
		if resp, err = (&http.Client{Transport: &http.Transport{ResponseHeaderTimeout: 5 * time.Second}}).Do(r); err == nil { //nolint:bodyclose // closed by the reading goroutine
			break
		}
	}
	if resp == nil {
		t.Fatal("given: the server did not answer")
	}
	reader := bufio.NewReader(resp.Body)
	_, err := reader.ReadString('\n')
	go func() {
		defer close(ended)
		defer func() { _ = resp.Body.Close() }()
		_, _ = io.Copy(io.Discard, reader)
	}()
	return err == nil, ended
}

// blockingWriter is the writer of a live channel on the server whose connection takes nothing more once blocked: a
// write waits until the write deadline is set to a time that has passed, as on a connection with a full buffer.
type blockingWriter struct {
	http.ResponseWriter
	mu       sync.Mutex
	blocked  bool
	hanging  chan struct{} // closed when a write waits
	released chan struct{} // closed when the write deadline has passed
	hang     sync.Once
	release  sync.Once
}

func newBlockingWriter(w http.ResponseWriter) *blockingWriter {
	return &blockingWriter{ResponseWriter: w, hanging: make(chan struct{}), released: make(chan struct{})}
}

func (w *blockingWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	blocked := w.blocked
	w.mu.Unlock()
	if !blocked {
		return w.ResponseWriter.Write(p)
	}
	w.hang.Do(func() { close(w.hanging) })
	<-w.released
	return 0, os.ErrDeadlineExceeded
}

func (w *blockingWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// SetWriteDeadline lets a waiting write fail when the deadline has passed and sets it on the connection.
func (w *blockingWriter) SetWriteDeadline(t time.Time) error {
	if !t.IsZero() && !t.After(time.Now()) {
		w.release.Do(func() { close(w.released) })
	}
	return http.NewResponseController(w.ResponseWriter).SetWriteDeadline(t)
}

// block lets every further write wait.
func (w *blockingWriter) block() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.blocked = true
}

// 019 TC-007 — when the service stops, its live channels end at once — also one whose writer hangs on a connection
// that takes nothing more — and the server returns without an error before the stop timeout (S-013, S-014).
func TestTC019_007_StoppingTheLiveService(t *testing.T) {
	// given: a service with the hub (behind the token check) on the server of the module; two open live channels; the
	// writer of the second is blocked and hangs on a message
	clock := newClock(noon)
	v := verifier(t, clock)
	hub := newHub(t, clock, live.Events{eventAB: {tokencheck.RoleAdmin, tokencheck.RoleUser}})
	second := make(chan *blockingWriter, 1)
	var requests atomic.Int32
	handler := tokencheck.RequireRoles(v, tokencheck.AllRoles...)(hub)
	mux := http.NewServeMux()
	mux.Handle("GET /live/events", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if requests.Add(1) == 2 {
			bw := newBlockingWriter(w)
			second <- bw
			w = bw
		}
		handler.ServeHTTP(w, r)
	}))
	address := freeAddress(t)
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	served := make(chan error, 1)
	go func() { served <- server.Serve(ctx, slog.New(slog.NewJSONHandler(&bytes.Buffer{}, nil)), address, mux) }()
	firstOpen, first := streamOver(t, address, tokenOf(clock, tokencheck.RoleAdmin, 30*time.Minute))
	secondOpen, secondEnded := streamOver(t, address, tokenOf(clock, tokencheck.RoleUser, 30*time.Minute))
	writer := <-second
	writer.block()
	_ = deliver(hub, delivery(eventAB, `{"x":1}`, noon))
	hanging := false
	select {
	case <-writer.hanging:
		hanging = true
	case <-time.After(wait):
	}

	// when
	stopped := time.Now()
	stop()

	// then
	if !firstOpen || !secondOpen || !hanging {
		t.Fatalf("before the stop: first open %v, second open %v, its writer hanging %v; want all", firstOpen, secondOpen, hanging)
	}
	for i, ended := range []<-chan struct{}{first, secondEnded} {
		select {
		case <-ended:
		case <-time.After(time.Until(stopped.Add(time.Second))):
			t.Errorf("channel %d still open 1 s after the stop; want it ended", i+1)
		}
	}
	select {
	case err := <-served:
		if err != nil {
			t.Fatalf("Serve returned %v; want no error", err)
		}
		if took := time.Since(stopped); took >= stopTimeout {
			t.Fatalf("Serve returned after %v; want before the stop timeout %v", took, stopTimeout)
		}
	case <-time.After(stopTimeout + 5*time.Second):
		t.Fatal("Serve did not return")
	}
}
