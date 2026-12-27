package gateway_test

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/ingogascher/go-service-kit/server"
	"github.com/ingogascher/go-service-kit/tokencheck"

	"github.com/ingogascher/go-service-kit/gateway"
	"github.com/ingogascher/go-service-kit/gateway/internal/support"
)

// shortReadTimeout is the read timeout F of the server in the tests (the default is 15 s, 006 TC-067).
const shortReadTimeout = time.Second

// answerWait is how long a test waits for an answer of the gateway.
const answerWait = 5 * time.Second

// upgradeGateway is the gateway in the server of the module (read timeout F) with the routes GET /live/ (role admin)
// and GET /offen/ (public) to a fake service that switches the connection; change adapts its configuration. It returns the address and the fake.
func upgradeGateway(t *testing.T, change ...func(*gateway.Config)) (string, *support.UpgradeFake) {
	t.Helper()
	fake := support.NewUpgradeFake(t)
	s := support.NewGateway(t, support.WithRoutes(
		gateway.Route{Method: http.MethodGet, Path: "/live/", Upstream: support.UpstreamService, Roles: []tokencheck.Role{tokencheck.RoleAdmin}},
		gateway.Route{Method: http.MethodGet, Path: "/offen/", Upstream: support.UpstreamService, Public: true},
	), support.WithConfig(func(c *gateway.Config) {
		c.Upstreams[support.UpstreamService] = mustParse(t, fake.Server.URL)
		for _, f := range change {
			f(c)
		}
	}))
	srv := server.New(s.Handler)
	srv.ReadTimeout = shortReadTimeout
	return support.Listen(t, srv), fake
}

// 018 TC-005 — an upgraded connection stays open beyond the read timeout of the server (S-010).
func TestTC018_005_UpgradedConnectionStaysOpen(t *testing.T) {
	// given: the gateway in the server of the module, read timeout F; a route with role admin to a fake service that
	// switches the connection and sends every line back; a valid token admin, origin = project address
	address, _ := upgradeGateway(t)
	c := support.Dial(t, address)

	// when: a WebSocket upgrade request, then a line after 2 × F
	_, _ = c.Conn.Write([]byte(support.UpgradeRequest("/live/socket", support.ProjectURL, tokenOf(tokencheck.RoleAdmin))))
	status, _ := c.Answer(answerWait)
	time.Sleep(2 * shortReadTimeout)
	_, _ = c.Conn.Write([]byte("hallo\n"))

	// then
	if status != http.StatusSwitchingProtocols {
		t.Fatalf("status %d, want 101", status)
	}
	if line := c.Line(answerWait); line != "hallo\n" {
		t.Fatalf("line %q came back, want %q", line, "hallo\n")
	}
}

// 018 TC-006 — an upgrade request needs the project address as origin (also on a public route), and token and roles
// like every request of its route (S-011, S-012).
func TestTC018_006_UpgradeOriginTokenRole(t *testing.T) {
	const evil = "http://evil.test"
	cases := []struct {
		name        string
		path        string
		origin      string // "": none
		role        tokencheck.Role
		wantStatus  int
		wantError   string // "": not checked
		wantReached bool
		upgrade     string // "": websocket
	}{
		{"/live/, project address, admin", "/live/x", support.ProjectURL, tokencheck.RoleAdmin, http.StatusSwitchingProtocols, "", true, ""},
		{"/live/, evil.test, admin", "/live/x", evil, tokencheck.RoleAdmin, http.StatusForbidden, "origin_not_allowed", false, ""},
		{"/live/, no origin, admin", "/live/x", "", tokencheck.RoleAdmin, http.StatusForbidden, "origin_not_allowed", false, ""},
		{"/offen/, evil.test, no token", "/offen/x", evil, "", http.StatusForbidden, "origin_not_allowed", false, ""},
		{"/live/, project address, no token", "/live/x", support.ProjectURL, "", http.StatusUnauthorized, "", false, ""},
		{"/live/, project address, user", "/live/x", support.ProjectURL, tokencheck.RoleUser, http.StatusForbidden, "forbidden", false, ""},
		{"/offen/, GET with Upgrade: h2c, no origin, no token", "/offen/x", "", "", 0, "", true, "h2c"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: GET /live/ (role admin) and the public GET /offen/ to a fake service that switches the connection
			address, fake := upgradeGateway(t)
			c := support.Dial(t, address)

			// when: an upgrade request of the case (WebSocket unless the case names another)
			request := support.UpgradeRequest(tc.path, tc.origin, tokenOf(tc.role))
			if tc.upgrade != "" {
				request = strings.Replace(request, "Upgrade: websocket", "Upgrade: "+tc.upgrade, 1)
			}
			_, _ = c.Conn.Write([]byte(request))
			status, body := c.Answer(answerWait)

			// then
			if tc.wantStatus != 0 && status != tc.wantStatus {
				t.Fatalf("status %d, want %d", status, tc.wantStatus)
			}
			if tc.wantError != "" && !isError(body, tc.wantError) {
				t.Fatalf("body %q, want {\"error\": %q}", body, tc.wantError)
			}
			if reached := fake.Requests() > 0; reached != tc.wantReached {
				t.Fatalf("service reached = %v, want %v", reached, tc.wantReached)
			}
		})
	}
}
