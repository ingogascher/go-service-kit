package gateway_test

import (
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/ingogascher/go-service-kit/tokencheck"
	"github.com/ingogascher/go-service-kit/tokencheck/tokentest"

	"github.com/ingogascher/go-service-kit/gateway"
	"github.com/ingogascher/go-service-kit/gateway/internal/support"
)

// 012 TC-010 — route table of the gateway: public only when marked (S-017).
func TestTC012_010_PublicOnlyWhenMarked(t *testing.T) {
	cases := []struct {
		name        string
		path        string
		wantReached bool
		wantStatus  int // 0: not checked
	}{
		{"GET /a (public)", "/a", true, 0},
		{"GET /b (not marked)", "/b", false, http.StatusUnauthorized},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: a gateway with two routes to the same service: GET /a public, GET /b without marking
			s := support.NewGateway(t, support.WithRoutes(
				gateway.Route{Method: http.MethodGet, Path: "/a", Upstream: support.UpstreamService, Public: true},
				gateway.Route{Method: http.MethodGet, Path: "/b", Upstream: support.UpstreamService},
			))

			// when: a request without a token
			w := s.Do(support.Request(http.MethodGet, tc.path, "", nil))

			// then
			if reached := len(s.Service.Requests()) > 0; reached != tc.wantReached {
				t.Fatalf("service reached: %v, want %v", reached, tc.wantReached)
			}
			if tc.wantStatus != 0 && w.Code != tc.wantStatus {
				t.Fatalf("status %d, want %d", w.Code, tc.wantStatus)
			}
		})
	}
}

// 012 TC-011 — the gateway does not start with a contradictory route table (S-018, S-019).
func TestTC012_011_NoStartWithContradictoryRouteTable(t *testing.T) {
	route := func(method, path, upstream string) gateway.Route {
		return gateway.Route{Method: method, Path: path, Upstream: upstream}
	}
	cases := []struct {
		name    string
		routes  []gateway.Route
		address string // address of the upstream konto ("" none)
		wantErr string // "" starts
	}{
		{"every route once, every upstream with an address", []gateway.Route{route("POST", "/x", "konto"), route("GET", "/x", "konto")}, "http://konto:8080", ""},
		{"POST /x twice", []gateway.Route{route("POST", "/x", "konto"), route("POST", "/x", "konto")}, "http://konto:8080", "POST /x"},
		{"upstream konto without an address", []gateway.Route{route("POST", "/x", "konto")}, "", "konto"},
		{"upstream konto with the address kein url", []gateway.Route{route("POST", "/x", "konto")}, "kein url", "konto"},
		{"route GET /x without an upstream", []gateway.Route{route("GET", "/x", "")}, "http://konto:8080", "GET /x"},
		{"upstream konto with the address http://:9000 (no host)", []gateway.Route{route("POST", "/x", "konto")}, "http://:9000", "konto"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: configuration and route table of the case, otherwise valid
			cfg, err := gateway.LoadConfig(func(k string) string {
				return map[string]string{"PROJECT_URL": "http://localhost:8080"}[k]
			})
			if err != nil {
				t.Fatalf("given: %v", err)
			}
			if tc.address != "" {
				cfg.Upstreams["konto"] = &url.URL{Opaque: tc.address}
				if u, err := url.Parse(tc.address); err == nil {
					cfg.Upstreams["konto"] = u
				}
			}

			// when: the gateway is built
			_, err = gateway.New(cfg, tc.routes, slog.New(slog.NewTextHandler(io.Discard, nil)))

			// then
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("does not start: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("error %v, want one naming %s", err, tc.wantErr)
			}
		})
	}
}

// 012 TC-012 — the gateway does not decide by role (S-020).
func TestTC012_012_NoDecisionByRole(t *testing.T) {
	// given: the role set of the test project (admin, user, editor); a gateway with a route that is not public
	s := support.NewGateway(t, support.WithConfig(func(c *gateway.Config) {
		c.Roles = []tokencheck.Role{tokencheck.RoleAdmin, tokencheck.RoleUser, "editor"}
	}))
	token := tokentest.Sign(tokentest.K1, tokentest.Standard().With("role", "editor"))

	// when: a request with a valid token of the role editor
	s.Do(support.Request(http.MethodGet, "/service-a/identity", token, nil))

	// then
	got := s.Service.Requests()
	if len(got) != 1 || got[0].Cookie != token {
		t.Fatalf("service got %d requests (%v), want one with the token", len(got), got)
	}
}
