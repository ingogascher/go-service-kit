package messagingtest

import (
	"context"
	"io"
	"net"
	"net/url"
	"sync"
	"testing"
)

// Proxy stands between a client and the broker: Cut separates them (open connections close, new ones are refused),
// Restore connects again, SwallowReplies lets the client's bytes through but drops everything the broker sends.
type Proxy struct {
	listener net.Listener
	target   string

	mu      sync.Mutex
	cut     bool
	swallow bool
	conns   []net.Conn
}

// NewProxy listens on 127.0.0.1 and forwards to the host and port of the broker URL; it stops when the test ends.
func NewProxy(t testing.TB, brokerURL string) *Proxy {
	t.Helper()
	u, err := url.Parse(brokerURL)
	if err != nil {
		t.Fatal(err)
	}
	var lc net.ListenConfig
	l, err := lc.Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p := &Proxy{listener: l, target: u.Host}
	t.Cleanup(func() {
		_ = l.Close()
		p.closeAll()
	})
	go p.serve()
	return p
}

// URL is the AMQP address of the proxy.
func (p *Proxy) URL() string { return "amqp://" + p.listener.Addr().String() + "/" }

// Cut closes every open connection and refuses new ones until Restore.
func (p *Proxy) Cut() {
	p.mu.Lock()
	p.cut = true
	p.swallow = false
	p.mu.Unlock()
	p.closeAll()
}

// Restore accepts connections again.
func (p *Proxy) Restore() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.cut = false
}

// SwallowReplies drops from now on everything the broker sends on the open connections.
func (p *Proxy) SwallowReplies() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.swallow = true
}

func (p *Proxy) closeAll() {
	p.mu.Lock()
	conns := p.conns
	p.conns = nil
	p.mu.Unlock()
	for _, c := range conns {
		_ = c.Close()
	}
}

func (p *Proxy) serve() {
	for {
		client, err := p.listener.Accept()
		if err != nil {
			return
		}
		p.mu.Lock()
		refused := p.cut
		p.mu.Unlock()
		if refused {
			_ = client.Close()
			continue
		}
		var d net.Dialer
		broker, err := d.DialContext(context.Background(), "tcp", p.target)
		if err != nil {
			_ = client.Close()
			continue
		}
		p.mu.Lock()
		p.conns = append(p.conns, client, broker)
		p.mu.Unlock()
		go func() {
			_, _ = io.Copy(broker, client)
			_ = broker.Close()
		}()
		go p.replies(client, broker)
	}
}

// replies copies from the broker to the client unless replies are swallowed.
func (p *Proxy) replies(client, broker net.Conn) {
	defer func() { _ = client.Close() }()
	buf := make([]byte, 32*1024)
	for {
		n, err := broker.Read(buf)
		if n > 0 {
			p.mu.Lock()
			swallow := p.swallow
			p.mu.Unlock()
			if !swallow {
				if _, werr := client.Write(buf[:n]); werr != nil {
					return
				}
			}
		}
		if err != nil {
			return
		}
	}
}
