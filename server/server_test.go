package server_test

import (
	"bufio"
	"io"
	"net"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ingogascher/go-service-kit/server"
)

// shortReadTimeout is the read timeout F of the tests (the default is 15 s).
const shortReadTimeout = time.Second

// bodyReader is a route that reads the whole body: 200 if it arrived, 400 if reading failed.
type bodyReader struct{ complete atomic.Bool }

func (b *bodyReader) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if _, err := io.ReadAll(r.Body); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	b.complete.Store(true)
	w.WriteHeader(http.StatusOK)
}

// serve runs the server on a free local port and returns its address.
func serve(t *testing.T, srv *http.Server) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = srv.Serve(listener) }()
	t.Cleanup(func() { _ = srv.Close() })
	return listener.Addr().String()
}

// sendStalled sends the head and the first half of the body, stalls, then sends the rest; it returns the status of
// the answer (0 if there is none).
func sendStalled(t *testing.T, address string, stall time.Duration) int {
	t.Helper()
	conn, err := net.Dial("tcp", address)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	_ = conn.SetDeadline(time.Now().Add(stall + 5*time.Second))
	if _, err := io.WriteString(conn, "POST /upload HTTP/1.1\r\nHost: service\r\nContent-Length: 10\r\n\r\nfirst"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(stall)
	_, _ = io.WriteString(conn, "-rest")
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		return 0
	}
	_ = resp.Body.Close()
	return resp.StatusCode
}

// A request whose head and body have not arrived within the read timeout is aborted.
func TestReadTimeout(t *testing.T) {
	cases := []struct {
		name    string
		stall   time.Duration
		want200 bool
	}{
		{"stall shorter than the read timeout (F - 20 %)", shortReadTimeout * 8 / 10, true},
		{"stall longer than the read timeout (F + 50 %)", shortReadTimeout * 3 / 2, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: the server of the building block with a route that reads the body; read timeout F
			route := &bodyReader{}
			srv := server.New(route)
			srv.ReadTimeout = shortReadTimeout
			address := serve(t, srv)

			// when
			status := sendStalled(t, address, tc.stall)

			// then
			if tc.want200 && (status != http.StatusOK || !route.complete.Load()) {
				t.Fatalf("status %d, body complete %v; want 200 with the whole body", status, route.complete.Load())
			}
			if !tc.want200 && (status == http.StatusOK || route.complete.Load()) {
				t.Fatalf("status %d, body complete %v; want the request aborted before the rest arrived", status, route.complete.Load())
			}
		})
	}
}

// Without a shorter setting the read timeout of the server is 15 s.
func TestDefaultReadTimeout(t *testing.T) {
	// given: a route
	route := &bodyReader{}

	// when
	srv := server.New(route)

	// then
	if srv.ReadTimeout != 15*time.Second {
		t.Fatalf("read timeout %v, want 15s", srv.ReadTimeout)
	}
}

// A request line or header beyond the limit is refused before the handler, so before log and trace: a few dozen of them
// would otherwise fill the memory of a small service (fundus 001 TC-040).
func TestOverlongHeadIsRefusedBeforeTheHandler(t *testing.T) {
	const allowed, tooLong = 8 << 10, 100 << 10
	cases := []struct {
		name       string
		path       int
		header     int
		wantStatus int
	}{
		{"long path within the limit", allowed, 0, http.StatusOK},
		{"path beyond the limit", tooLong, 0, http.StatusRequestHeaderFieldsTooLarge},
		{"header beyond the limit", 1, tooLong, http.StatusRequestHeaderFieldsTooLarge},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: a server with a route that notes whether it was reached
			route := &bodyReader{}
			address := serve(t, server.New(route))
			req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+address+"/"+strings.Repeat("p", tc.path), nil)
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("X-Filler", strings.Repeat("h", tc.header))

			// when
			resp, err := http.DefaultClient.Do(req)

			// then
			if err != nil {
				t.Fatal(err)
			}
			_ = resp.Body.Close()
			if resp.StatusCode != tc.wantStatus {
				t.Fatalf("status %d, want %d", resp.StatusCode, tc.wantStatus)
			}
			if reached := route.complete.Load(); reached != (tc.wantStatus == http.StatusOK) {
				t.Fatalf("handler reached: %v", reached)
			}
		})
	}
}
