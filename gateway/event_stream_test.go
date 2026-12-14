package gateway_test

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/ingogascher/go-service-kit/server"
	"github.com/ingogascher/go-service-kit/tokencheck"

	"github.com/ingogascher/go-service-kit/gateway"
	"github.com/ingogascher/go-service-kit/gateway/internal/support"
)

// streamPath is the path of the event stream of the fake service behind the gateway.
const streamPath = "/service-a/stream"

// line is a line of an event stream and when it arrived.
type line struct {
	text string
	at   time.Time
}

// stream is an event stream opened through the gateway: its lines as they arrive, and when it ended.
type stream struct {
	lines chan line
	ended chan time.Time
}

// openStream opens GET path at the address with a valid token (role user) and reads it until it ends; status 0 if
// there was no answer.
func openStream(t *testing.T, address, path string) (int, *stream) {
	t.Helper()
	s := &stream{lines: make(chan line, 100), ended: make(chan time.Time, 1)}
	var resp *http.Response
	for deadline := time.Now().Add(5 * time.Second); resp == nil && time.Now().Before(deadline); {
		r, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+address+path, nil)
		tokencheck.AddCookie(r, tokenOf(tokencheck.RoleUser))
		var err error
		if resp, err = (&http.Client{Transport: &http.Transport{ResponseHeaderTimeout: answerWait}}).Do(r); err != nil { //nolint:bodyclose // closed by the reading goroutine
			time.Sleep(50 * time.Millisecond)
		}
	}
	if resp == nil {
		s.ended <- time.Now()
		return 0, s
	}
	go func() {
		defer func() { _ = resp.Body.Close() }()
		reader := bufio.NewReader(resp.Body)
		for {
			text, err := reader.ReadString('\n')
			if text != "" {
				s.lines <- line{text: text, at: time.Now()}
			}
			if err != nil {
				s.ended <- time.Now()
				return
			}
		}
	}()
	return resp.StatusCode, s
}

// next is the next line within the timeout (false if none came).
func (s *stream) next(timeout time.Duration) (line, bool) {
	select {
	case l := <-s.lines:
		return l, true
	case <-time.After(timeout):
		return line{}, false
	}
}

// endedWithin tells whether the stream ended within the timeout, and when.
func (s *stream) endedWithin(timeout time.Duration) (time.Time, bool) {
	select {
	case at := <-s.ended:
		return at, true
	case <-time.After(timeout):
		return time.Time{}, false
	}
}

// streamGateway is the gateway of the tests with its service fake replaced by the event stream fake.
func streamGateway(t *testing.T, fake *support.EventStreamFake) *support.Setup {
	t.Helper()
	return support.NewGateway(t, support.WithConfig(func(c *gateway.Config) {
		c.Upstreams[support.UpstreamService] = mustParse(t, fake.Server.URL)
	}))
}

// 019 TC-010 (Wächter) — an event stream stays open through the gateway beyond read timeout and idle timeout of the
// server, and a message arrives within 1 s after it was sent (S-016, S-017).
func TestTC019_010_EventStreamThroughTheGateway(t *testing.T) {
	// given: the gateway in the server of the module with read timeout 1 s and idle timeout 2 s; a fake service that
	// answers text/event-stream, sends a keep-alive, is silent for 4 s, then sends a message
	fake := support.NewEventStreamFake(t, 4*time.Second, 0)
	srv := server.New(streamGateway(t, fake).Handler)
	srv.ReadTimeout = time.Second
	srv.IdleTimeout = 2 * time.Second
	address := support.Listen(t, srv)

	// when: a signed-in client opens the stream through the gateway
	status, s := openStream(t, address, streamPath)

	// then
	if status != http.StatusOK {
		t.Fatalf("status %d, want 200", status)
	}
	var message line
	for {
		l, ok := s.next(4*time.Second + 2*time.Second)
		if !ok {
			t.Fatal("no message arrived; want the stream open after 4 s with the message")
		}
		if strings.HasPrefix(l.text, "event:") {
			message = l
			break
		}
	}
	if late := message.at.Sub(fake.SentAt()); late > time.Second {
		t.Fatalf("the message arrived %v after it was sent; want within 1 s", late)
	}
}

// answer is what a client got for an ordinary request: the status (0: none) and when.
type answer struct {
	status int
	at     time.Time
}

// ordinary sends GET path at the address with a valid token and returns the answer on a channel.
func ordinary(t *testing.T, address, path string) <-chan answer {
	t.Helper()
	out := make(chan answer, 1)
	go func() {
		r, _ := http.NewRequestWithContext(context.WithoutCancel(t.Context()), http.MethodGet, "http://"+address+path, nil)
		tokencheck.AddCookie(r, tokenOf(tokencheck.RoleUser))
		resp, err := (&http.Client{Transport: &http.Transport{}}).Do(r)
		if err != nil {
			out <- answer{at: time.Now()}
			return
		}
		_, err = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
		if err != nil {
			out <- answer{at: time.Now()}
			return
		}
		out <- answer{status: resp.StatusCode, at: time.Now()}
	}()
	return out
}

// ending is how and when Serve returned.
type ending struct {
	err error
	at  time.Time
}

// freeGatewayAddress is a local address no one listens on.
func freeGatewayAddress(t *testing.T) string {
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

// receive is the next value of the channel within the timeout (false if none came).
func receive[T any](ch <-chan T, timeout time.Duration) (T, bool) {
	select {
	case v := <-ch:
		return v, true
	case <-time.After(timeout):
		var zero T
		return zero, false
	}
}

// serveGateway serves the handler with the server of the module and the stop timeout until stop is called; Serve's
// ending comes on the channel.
func serveGateway(t *testing.T, handler http.Handler, stopTimeout time.Duration) (string, context.CancelFunc, <-chan ending) {
	t.Helper()
	address := freeGatewayAddress(t)
	ctx, stop := context.WithCancel(t.Context())
	t.Cleanup(stop)
	served := make(chan ending, 1)
	go func() {
		err := server.Serve(ctx, support.Logger(&bytes.Buffer{}), address, handler, server.WithStopTimeout(stopTimeout))
		served <- ending{err: err, at: time.Now()}
	}()
	return address, stop, served
}

// waitForSlowRequest waits until the ordinary request reached the fake service.
func waitForSlowRequest(fake *support.EventStreamFake) {
	for deadline := time.Now().Add(answerWait); fake.SlowRequests() == 0 && time.Now().Before(deadline); {
		time.Sleep(10 * time.Millisecond)
	}
}

// 019 TC-011 — when the gateway stops, forwarded event streams end at once, ordinary requests run to the stop timeout;
// it ends without an error before the stop timeout, with an error if an ordinary request runs longer (S-018, S-019,
// S-020).
func TestTC019_011_StoppingTheGateway(t *testing.T) {
	const stopTimeout = 2 * time.Second
	cases := []struct {
		name       string
		slow       time.Duration
		wantStatus int  // of the ordinary request; 0: broken off without an answer
		wantError  bool // the gateway ends with an error 0 to 0.5 s after the stop timeout; else without one before it
	}{
		{"ordinary request of 1 s", time.Second, http.StatusOK, false},
		{"ordinary request of 5 s", 5 * time.Second, 0, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: the gateway served by the module with stop timeout 2 s; an open forwarded event stream and an
			// ordinary request whose service answers after the duration of the case
			fake := support.NewEventStreamFake(t, 0, tc.slow)
			address, stop, served := serveGateway(t, streamGateway(t, fake).Handler, stopTimeout)
			_, s := openStream(t, address, streamPath)
			_, _ = s.next(answerWait)
			answered := ordinary(t, address, "/service-a/slow")
			waitForSlowRequest(fake)

			// when: the gateway gets the signal to stop
			stopped := time.Now()
			stop()

			// then
			streamEnd, streamEnded := s.endedWithin(answerWait)
			got, _ := receive(answered, tc.slow+answerWait)
			end, ended := receive(served, 15*time.Second)
			if !streamEnded || streamEnd.Sub(stopped) > 500*time.Millisecond {
				t.Errorf("event stream ended %v (%v after the stop); want within 0.5 s", streamEnded, streamEnd.Sub(stopped))
			}
			if got.status != tc.wantStatus {
				t.Errorf("ordinary request got %d; want %d (0: broken off without an answer)", got.status, tc.wantStatus)
			}
			took := end.at.Sub(stopped)
			endedRight := (!tc.wantError && end.err == nil && took < stopTimeout) ||
				(tc.wantError && end.err != nil && took >= stopTimeout && took <= stopTimeout+500*time.Millisecond)
			if !ended || !endedRight {
				t.Errorf("gateway ended %v after %v with %v; want error = %v, before %v without one, else 0 to 0.5 s after it",
					ended, took, end.err, tc.wantError, stopTimeout)
			}
		})
	}
}
