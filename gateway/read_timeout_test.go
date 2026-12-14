package gateway_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/ingogascher/go-service-kit/server"

	"github.com/ingogascher/go-service-kit/gateway"
	"github.com/ingogascher/go-service-kit/gateway/internal/support"
)

// shortHeadTimeout is the head timeout K of the server in the tests (the default is 10 s).
const shortHeadTimeout = 500 * time.Millisecond

// slowBody is the body the client of TC-009 sends.
var slowBody = strings.Repeat("a", 4096)

// 018 TC-009 — a route can have its own read timeout; without one the read timeout of the server counts; the head
// timeout stays (S-015).
func TestTC018_009_ReadTimeoutPerRoute(t *testing.T) {
	cases := []struct {
		name         string
		path         string
		headOver     time.Duration // the head spread over this (0: at once)
		bodyOver     time.Duration
		wantComplete bool
		wantNoReach  bool // the request reaches no service at all
	}{
		{"/langsam/, body over 2 × F", "/langsam/x", 0, 2 * shortReadTimeout, true, false},
		{"/langsam/, body over 4 × F", "/langsam/x", 0, 4 * shortReadTimeout, false, false},
		{"/normal/, body over 2 × F", "/normal/x", 0, 2 * shortReadTimeout, false, false},
		{"/langsam/, head over 2 × K", "/langsam/x", 2 * shortHeadTimeout, 0, false, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: the gateway in the server of the module with read timeout F and head timeout K; public routes
			// POST /langsam/ (own read timeout 3 × F) and POST /normal/ (none)
			s := support.NewGateway(t, support.WithRoutes(
				gateway.Route{Method: http.MethodPost, Path: "/langsam/", Upstream: support.UpstreamService, Public: true, ReadTimeout: new(3 * shortReadTimeout)},
				gateway.Route{Method: http.MethodPost, Path: "/normal/", Upstream: support.UpstreamService, Public: true},
			))
			srv := server.New(s.Handler)
			srv.ReadTimeout = shortReadTimeout
			srv.ReadHeaderTimeout = shortHeadTimeout
			c := support.Dial(t, support.Listen(t, srv))
			head := fmt.Sprintf("POST %s HTTP/1.1\r\nHost: localhost:8080\r\nOrigin: %s\r\nContent-Length: %d\r\n\r\n", tc.path, support.ProjectURL, len(slowBody))

			// when: the client sends head and body as in the case
			if tc.headOver > 0 {
				c.SendSpread(head, tc.headOver)
				c.SendSpread(slowBody, 0)
			} else {
				_, _ = c.Conn.Write([]byte(head))
				c.SendSpread(slowBody, tc.bodyOver)
			}
			c.Answer(answerWait)

			// then
			got := s.Service.Requests()
			complete := false
			for _, r := range got {
				complete = complete || string(r.Body) == slowBody
			}
			if complete != tc.wantComplete {
				t.Fatalf("service got the whole body = %v, want %v", complete, tc.wantComplete)
			}
			if tc.wantNoReach && len(got) != 0 {
				t.Fatalf("service got %d requests, want none", len(got))
			}
		})
	}
}
