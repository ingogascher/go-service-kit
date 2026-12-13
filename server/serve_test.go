package server_test

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/ingogascher/go-service-kit/server"
)

// run is what happened while the server ran: the status of the request (0: none answered), the error Serve ended
// with and the log lines.
type run struct {
	status int
	err    error
	logs   []map[string]any
}

// logLine is the first log line with the event name, nil if there is none.
func (r run) logLine(event string) map[string]any {
	for _, line := range r.logs {
		if line["event.name"] == event {
			return line
		}
	}
	return nil
}

// listenAddress is the listen_address of the start line.
func (r run) listenAddress() string {
	address, _ := r.logLine("service.started")["listen_address"].(string)
	return address
}

// serveOnce runs Serve on the address, sends one request to the route (to 127.0.0.1 for an address without host)
// while it runs, then ends the context and waits for Serve.
func serveOnce(t *testing.T, address string) run {
	t.Helper()
	var logs bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logs, nil))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- server.Serve(ctx, logger, address, &bodyReader{}) }()
	target := address
	if strings.HasPrefix(target, ":") {
		target = "127.0.0.1" + target
	}
	client := &http.Client{Timeout: 200 * time.Millisecond}
	var out run
	for deadline := time.Now().Add(5 * time.Second); out.status == 0 && time.Now().Before(deadline); {
		select {
		case out.err = <-done:
			out.logs = parseLines(t, logs.Bytes())
			return out
		default:
		}
		if resp, err := client.Get("http://" + target + "/"); err == nil {
			out.status = resp.StatusCode
			_ = resp.Body.Close()
		}
	}
	cancel()
	select {
	case out.err = <-done:
	case <-time.After(15 * time.Second):
		t.Fatal("Serve did not end after the context ended")
	}
	out.logs = parseLines(t, logs.Bytes())
	return out
}

func parseLines(t *testing.T, output []byte) []map[string]any {
	t.Helper()
	var lines []map[string]any
	for _, raw := range bytes.Split(bytes.TrimSpace(output), []byte("\n")) {
		if len(raw) == 0 {
			continue
		}
		var line map[string]any
		if err := json.Unmarshal(raw, &line); err != nil {
			t.Fatalf("log line %q: %v", raw, err)
		}
		lines = append(lines, line)
	}
	return lines
}

// freeAddress is a local address no one listens on.
func freeAddress(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := l.Addr().String()
	_ = l.Close()
	return address
}

// busyAddress is a local address another listener holds until the test ends.
func busyAddress(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	return l.Addr().String()
}

// unsetAddress is the address of an environment without LISTEN_ADDRESS.
func unsetAddress(*testing.T) string {
	return server.ListenAddress(func(string) string { return "" })
}

// answeredAndLogged: the request got 200, start (with the address) and stop are logged, Serve ended without error.
func answeredAndLogged(t *testing.T, address string, r run) {
	t.Helper()
	if r.status != http.StatusOK {
		t.Errorf("status %d, want 200", r.status)
	}
	if got := r.listenAddress(); got != address {
		t.Errorf("start line with listen_address %q, want %q", got, address)
	}
	if r.logLine("service.stopped") == nil {
		t.Error("no line service.stopped")
	}
	if r.err != nil {
		t.Errorf("Serve ended with %v, want no error", r.err)
	}
}

// failedNamingTheAddress: Serve ended with an error naming the address; no request was answered.
func failedNamingTheAddress(t *testing.T, address string, r run) {
	t.Helper()
	if r.err == nil || !strings.Contains(r.err.Error(), address) {
		t.Errorf("Serve ended with %v, want an error naming %s", r.err, address)
	}
	if r.status != 0 {
		t.Errorf("request answered with %d, want none", r.status)
	}
}

// listensOn8080: the server listened on :8080 and answered there.
func listensOn8080(t *testing.T, _ string, r run) {
	t.Helper()
	if got := r.listenAddress(); !strings.HasSuffix(got, ":8080") {
		t.Errorf("listened on %q, want :8080", got)
	}
	if r.status != http.StatusOK {
		t.Errorf("status on :8080 %d, want 200", r.status)
	}
}

// Serve starts on the address, logs start and stop, and ends with the context — or at once if it cannot listen.
func TestServeStartsAndStops(t *testing.T) {
	cases := []struct {
		name    string
		address func(*testing.T) string
		then    func(t *testing.T, address string, r run)
	}{
		{"free port", freeAddress, answeredAndLogged},
		{"port in use", busyAddress, failedNamingTheAddress},
		{"LISTEN_ADDRESS empty", unsetAddress, listensOn8080},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: the server of the building block with a route; the address of the case; the log is captured
			address := tc.address(t)

			// when
			r := serveOnce(t, address)

			// then
			tc.then(t, address, r)
		})
	}
}
