package overview_test

import (
	"strings"
	"testing"

	"github.com/ingogascher/go-service-kit/overview"
)

// gatewayRouteVariants are routes of the gateway of the fixture in every variant of access and exceptions, with roles
// as constants like the gateway template, from a package variable and from a function call.
const gatewayRouteVariants = `package gateway

import (
	"net/http"
	"time"

	"github.com/ingogascher/go-service-kit/gateway"
	"github.com/ingogascher/go-service-kit/tokencheck"
)

// RoleEditor is a role of the project.
const RoleEditor tokencheck.Role = "editor"

var editors = []tokencheck.Role{tokencheck.RoleAdmin, RoleEditor}

func adminRoles() []tokencheck.Role { return []tokencheck.Role{tokencheck.RoleAdmin} }

// MoreRoutes are routes in every variant.
var MoreRoutes = []gateway.Route{
	{Method: http.MethodGet, Path: "/offen/", Upstream: UpstreamA, Public: true},
	{Method: http.MethodGet, Path: "/angemeldet/", Upstream: UpstreamA},
	{Method: http.MethodGet, Path: "/redaktion/", Upstream: UpstreamA, Roles: []tokencheck.Role{tokencheck.RoleAdmin, RoleEditor}},
	{Method: http.MethodGet, Path: "/variable/", Upstream: "service-b", Roles: editors},
	{Method: http.MethodGet, Path: "/aufruf/", Upstream: "service-b", Roles: adminRoles()},
	{Method: http.MethodGet, Path: "/doku/", Upstream: "service-b", StripPrefix: true},
	{Method: http.MethodPost, Path: "/upload/", Upstream: UpstreamA, MaxBodyBytes: new(int64(101 << 20))},
	{Method: http.MethodPost, Path: "/langsam/", Upstream: UpstreamA, ReadTimeout: new(5 * time.Minute)},
	{Method: http.MethodGet, Path: "/rabbit/", Upstream: "service-b", PassAuthorization: true},
	{Method: http.MethodGet, Path: "/grafana/", Upstream: "service-b", WithoutToken: true},
}
`

// routeRows are the rows of a route table (lines starting with "| GET" or "| POST").
func routeRows(routes string) []string {
	var out []string
	for _, line := range strings.Split(routes, "\n") {
		if strings.HasPrefix(line, "| GET ") || strings.HasPrefix(line, "| POST ") {
			out = append(out, line)
		}
	}
	return out
}

// rowsWith are the rows that contain part.
func rowsWith(rows []string, part string) []string {
	var out []string
	for _, row := range rows {
		if strings.Contains(row, part) {
			out = append(out, row)
		}
	}
	return out
}

// edgeCount is how often the charts have an edge from a node named from to a node whose name contains to.
func edgeCount(cs []chart, from, to string) int {
	n := 0
	for _, e := range namedEdges(cs) {
		names, _, _ := strings.Cut(e, "\t")
		if f, tt, _ := strings.Cut(names, "→"); f == from && strings.Contains(tt, to) {
			n++
		}
	}
	return n
}

// 018 TC-010, 056 TC-010 — the overview of the gateway names per route the access (public, token, roles or a gap) and its
// exceptions; the data flows of the umbrella show gateway → each target once (S-017).
func TestTC018_010_GatewayOverviewAccessPerRoute(t *testing.T) {
	// given: the umbrella fixture; its gateway with routes public, signed-in, roles admin and editor (constants, a
	// package variable, a function call), a prefix route, own limit 101 MiB, own read timeout 5 min, Authorization,
	// one without token for its target
	root := umbrella(t)
	gw := root + "/modules/gateway"
	write(t, gw, "internal/gateway/more_routes.go", gatewayRouteVariants)

	// when: the overview of the gateway, then the one of the umbrella are generated
	generate(t, gw, overview.Gateway)
	generate(t, root, overview.Umbrella)

	// then
	rows := routeRows(section(read(t, gw, readme), "Wege"))
	access := []struct{ path, cell string }{
		{"/offen/", "| öffentlich |"},
		{"/angemeldet/", "| Token |"},
		{"/redaktion/", "| admin, editor |"},
		{"/variable/", "| admin, editor |"},
		{"/aufruf/", "| Lücke: Rollen nicht lesbar |"},
	}
	for _, a := range access {
		if len(rowsWith(rowsWith(rows, a.path), a.cell)) != 1 {
			t.Errorf("%s not with access %s:\n%s", a.path, a.cell, strings.Join(rows, "\n"))
		}
	}
	if len(rowsWith(rowsWith(rows, "/aufruf/"), "Token")) != 0 {
		t.Errorf("/aufruf/ with „Token“:\n%s", strings.Join(rows, "\n"))
	}
	exceptions := []struct{ path, word string }{
		{"/doku/", "Präfix"},
		{"/upload/", "Grenze"},
		{"/langsam/", "Lesezeit"},
		{"/rabbit/", "Authorization"},
		{"/grafana/", "kein Token für das Ziel"}, // 056 TC-010
	}
	for _, e := range exceptions {
		if with := rowsWith(rows, e.word); len(with) != 1 || !strings.Contains(with[0], e.path) {
			t.Errorf("„%s“ not only at %s: %q", e.word, e.path, with)
		}
	}
	cs := charts(read(t, root, dataFlows))
	for _, target := range []string{"service-a", "service-b"} {
		if n := edgeCount(cs, "gateway", target); n != 1 {
			t.Errorf("gateway → %s %d times, want once: %q", target, n, namedEdges(cs))
		}
	}
}
