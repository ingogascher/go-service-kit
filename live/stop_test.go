package live_test

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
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

// 019 TC-007 — when the service stops, its live channels end at once and the server returns without an error before
// the stop timeout (S-013, S-014).
func TestTC019_007_StoppingTheLiveService(t *testing.T) {
	// given: a service with the hub (behind the token check) on the server of the module; two open live channels
	clock := newClock(noon)
	v := verifier(t, clock)
	hub, err := live.New(live.Config{Events: live.Events{eventAB: {tokencheck.RoleAdmin}}, Clock: clock})
	if err != nil {
		t.Fatalf("given: hub not set up: %v", err)
	}
	mux := http.NewServeMux()
	mux.Handle("GET /live/events", tokencheck.RequireRoles(v, tokencheck.AllRoles...)(hub))
	address := freeAddress(t)
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	served := make(chan error, 1)
	go func() { served <- server.Serve(ctx, slog.New(slog.NewJSONHandler(&bytes.Buffer{}, nil)), address, mux) }()
	firstOpen, first := streamOver(t, address, tokenOf(clock, tokencheck.RoleAdmin, 30*time.Minute))
	secondOpen, second := streamOver(t, address, tokenOf(clock, tokencheck.RoleUser, 30*time.Minute))

	// when
	stopped := time.Now()
	stop()

	// then
	if !firstOpen || !secondOpen {
		t.Fatalf("before the stop: first open %v, second open %v; want both open (keep-alive received)", firstOpen, secondOpen)
	}
	for i, ended := range []<-chan struct{}{first, second} {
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
