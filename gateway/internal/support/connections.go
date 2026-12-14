package support

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// UpgradeFake stands in for a service that switches the connection to WebSocket and sends every line back; it counts
// the requests that reach it.
type UpgradeFake struct {
	Server   *httptest.Server
	requests atomic.Int64
}

// NewUpgradeFake starts the fake; it stops with the test.
func NewUpgradeFake(t *testing.T) *UpgradeFake {
	t.Helper()
	f := &UpgradeFake{}
	f.Server = httptest.NewServer(f)
	t.Cleanup(f.Server.Close)
	return f
}

// Requests is the number of requests that reached the fake.
func (f *UpgradeFake) Requests() int { return int(f.requests.Load()) }

// ServeHTTP switches the connection (101) and echoes lines until the client closes it.
func (f *UpgradeFake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.requests.Add(1)
	if !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "no_upgrade"})
		return
	}
	conn, rw, err := http.NewResponseController(w).Hijack()
	if err != nil {
		return
	}
	defer func() { _ = conn.Close() }()
	_, _ = rw.WriteString("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n\r\n")
	_ = rw.Flush()
	for {
		line, err := rw.ReadString('\n')
		if err != nil {
			return
		}
		_, _ = rw.WriteString(line)
		_ = rw.Flush()
	}
}

// StreamFake stands in for a service that tells when the first bytes of a body arrive (FirstBytes is closed then)
// and reads the body to its end.
type StreamFake struct {
	Server     *httptest.Server
	FirstBytes chan struct{}
	once       sync.Once
}

// NewStreamFake starts the fake; it stops with the test.
func NewStreamFake(t *testing.T) *StreamFake {
	t.Helper()
	f := &StreamFake{FirstBytes: make(chan struct{})}
	f.Server = httptest.NewServer(f)
	t.Cleanup(f.Server.Close)
	return f
}

// ServeHTTP reads the body, closing FirstBytes at the first byte, and answers 200.
func (f *StreamFake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	buf := make([]byte, 4096)
	for {
		n, err := r.Body.Read(buf)
		if n > 0 {
			f.once.Do(func() { close(f.FirstBytes) })
		}
		if err != nil {
			break
		}
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// Listen serves the server on a free local port until the test ends and returns its address.
func Listen(t *testing.T, srv *http.Server) string {
	t.Helper()
	var lc net.ListenConfig
	listener, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = srv.Serve(listener) }()
	t.Cleanup(func() { _ = srv.Close() })
	return listener.Addr().String()
}

// UpgradeRequest is a WebSocket upgrade request to the path; origin "" sends none, token "" no cookie.
func UpgradeRequest(path, origin, token string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "GET %s HTTP/1.1\r\nHost: localhost:8080\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n", path)
	b.WriteString("Sec-WebSocket-Version: 13\r\nSec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\n")
	if origin != "" {
		fmt.Fprintf(&b, "Origin: %s\r\n", origin)
	}
	if token != "" {
		fmt.Fprintf(&b, "Cookie: access_token=%s\r\n", token)
	}
	b.WriteString("\r\n")
	return b.String()
}

// Connection is a client connection to a server under test.
type Connection struct {
	Conn   net.Conn
	Reader *bufio.Reader
}

// Dial opens a connection to the address; it is closed with the test.
func Dial(t *testing.T, address string) *Connection {
	t.Helper()
	var d net.Dialer
	conn, err := d.DialContext(t.Context(), "tcp", address)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return &Connection{Conn: conn, Reader: bufio.NewReader(conn)}
}

// Answer reads the answer within the timeout: status and body (status 0 if none came).
func (c *Connection) Answer(timeout time.Duration) (int, string) {
	_ = c.Conn.SetReadDeadline(time.Now().Add(timeout))
	resp, err := http.ReadResponse(c.Reader, nil)
	if err != nil {
		return 0, ""
	}
	if resp.StatusCode == http.StatusSwitchingProtocols {
		return resp.StatusCode, ""
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	return resp.StatusCode, string(body)
}

// Line reads one line within the timeout ("" if none came).
func (c *Connection) Line(timeout time.Duration) string {
	_ = c.Conn.SetReadDeadline(time.Now().Add(timeout))
	line, _ := c.Reader.ReadString('\n')
	return line
}

// SendSpread sends text in four parts spread evenly over d (the first part at once); write errors end it early
// (the server closed the connection).
func (c *Connection) SendSpread(text string, d time.Duration) {
	const parts = 4
	size := (len(text) + parts - 1) / parts
	for i := 0; i < len(text); i += size {
		if i > 0 {
			time.Sleep(d / (parts - 1))
		}
		end := min(i+size, len(text))
		if _, err := io.WriteString(c.Conn, text[i:end]); err != nil {
			return
		}
	}
}
