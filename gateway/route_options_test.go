package gateway_test

import (
	"bytes"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/ingogascher/go-service-kit/tokencheck"
	"github.com/ingogascher/go-service-kit/tokencheck/tokentest"

	"github.com/ingogascher/go-service-kit/gateway"
	"github.com/ingogascher/go-service-kit/gateway/internal/support"
)

// 018 TC-002 — the gateway starts only with a consistent route table: roles of the role set, a public route without
// roles, a prefix route as subtree, positive limit and read timeout (S-003, S-004, S-009, S-016).
func TestTC018_002_StartOnlyWithConsistentRouteTable(t *testing.T) {
	cases := []struct {
		name      string
		route     gateway.Route
		wantStart bool
		wantNames []string // parts of the error
	}{
		{"GET /x/, roles admin and editor", gateway.Route{Method: "GET", Path: "/x/", Roles: []tokencheck.Role{tokencheck.RoleAdmin, "editor"}}, true, nil},
		{"GET /x/, role chef (not in the role set)", gateway.Route{Method: "GET", Path: "/x/", Roles: []tokencheck.Role{"chef"}}, false, []string{"GET /x/", "chef"}},
		{"GET /x/, public with role admin", gateway.Route{Method: "GET", Path: "/x/", Public: true, Roles: []tokencheck.Role{tokencheck.RoleAdmin}}, false, []string{"GET /x/"}},
		{"GET /x/, public without roles", gateway.Route{Method: "GET", Path: "/x/", Public: true}, true, nil},
		{"GET /x/, prefix route", gateway.Route{Method: "GET", Path: "/x/", StripPrefix: true}, true, nil},
		{"GET /x, prefix route", gateway.Route{Method: "GET", Path: "/x", StripPrefix: true}, false, []string{"GET /x"}},
		{"GET /x/{id}/, prefix route with wildcard", gateway.Route{Method: "GET", Path: "/x/{id}/", StripPrefix: true}, false, []string{"GET /x/{id}/"}},
		{"GET example.org/x/, prefix route with host", gateway.Route{Method: "GET", Path: "example.org/x/", StripPrefix: true}, false, []string{"GET example.org/x/"}},
		{"GET /, prefix route", gateway.Route{Method: "GET", Path: "/", StripPrefix: true}, false, []string{"GET /"}},
		{"POST /x/, own limit 0", gateway.Route{Method: "POST", Path: "/x/", MaxBodyBytes: new(int64(0))}, false, []string{"POST /x/", "MaxBodyBytes"}},
		{"POST /x/, own read timeout -1 s", gateway.Route{Method: "POST", Path: "/x/", ReadTimeout: new(-time.Second)}, false, []string{"POST /x/", "ReadTimeout"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: the configuration of the test project (role set admin, user, editor); the route of the case
			cfg, err := gateway.LoadConfig(func(k string) string {
				return map[string]string{"PROJECT_URL": support.ProjectURL}[k]
			}, "konto")
			if err != nil {
				t.Fatalf("given: %v", err)
			}
			cfg.Roles = projectRoles
			route := tc.route
			route.Upstream = "konto"

			// when: the gateway is built
			_, err = gateway.New(cfg, []gateway.Route{route}, slog.New(slog.NewTextHandler(io.Discard, nil)))

			// then
			if tc.wantStart {
				if err != nil {
					t.Fatalf("does not start: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("starts, want an error naming %v", tc.wantNames)
			}
			for _, part := range tc.wantNames {
				if !strings.Contains(err.Error(), part) {
					t.Fatalf("error %q does not name %q", err, part)
				}
			}
		})
	}
}

// 018 TC-003 — after a renewal on a route with roles, the role of the new token decides (S-005).
func TestTC018_003_RoleAfterRenewal(t *testing.T) {
	cases := []struct {
		name          string
		oldRole       tokencheck.Role
		renewedRole   tokencheck.Role // "": the auth service refuses
		wantStatus    int
		wantReached   bool
		wantNewCookie bool
	}{
		{"old user, renewed admin", tokencheck.RoleUser, tokencheck.RoleAdmin, http.StatusOK, true, true},
		{"old admin, renewed user", tokencheck.RoleAdmin, tokencheck.RoleUser, http.StatusForbidden, false, true},
		{"old user, renewal refused", tokencheck.RoleUser, "", http.StatusUnauthorized, false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: a route with the role admin; the token of the case expired 1 s ago (within the idle timeout); the
			// fake auth service renews to a token of the case or refuses
			s := support.NewGateway(t, support.WithRoutes(
				gateway.Route{Method: http.MethodGet, Path: "/service-a/", Upstream: support.UpstreamService, Roles: []tokencheck.Role{tokencheck.RoleAdmin}},
			))
			old := tokentest.Sign(tokentest.K1, tokentest.Standard().With("role", string(tc.oldRole)).ExpiredFor(time.Second))
			renewed := ""
			if tc.renewedRole == "" {
				s.Auth.RefreshStatus = http.StatusUnauthorized
			} else {
				renewed = tokentest.Sign(tokentest.K1, support.T2Claims.With("role", string(tc.renewedRole)))
				s.Auth.RefreshToken = renewed
			}

			// when: a GET request to the route
			w := s.Do(support.Request(http.MethodGet, examplePath, old, nil))

			// then
			if w.Code != tc.wantStatus {
				t.Fatalf("status %d, want %d", w.Code, tc.wantStatus)
			}
			got := s.Service.Requests()
			if tc.wantReached && (len(got) != 1 || got[0].Cookie != renewed) {
				t.Fatalf("service got %v, want one request with the new token", got)
			}
			if !tc.wantReached && len(got) != 0 {
				t.Fatalf("service got %d requests, want none", len(got))
			}
			if c := support.TokenCookie(w); tc.wantNewCookie && (c == nil || c.Value != renewed) {
				t.Fatalf("cookie %v, want the new token", c)
			}
			if tc.wantStatus == http.StatusForbidden && !isError(w.Body.String(), "forbidden") {
				t.Fatalf("body %q, want {\"error\": \"forbidden\"}", w.Body.String())
			}
		})
	}
}

// 018 TC-004 — a prefix route forwards the path without its prefix and sets X-Forwarded-Prefix; X-Forwarded-Prefix of
// the client reaches no service; %2F stays encoded; unnormalized paths stay 404 (S-006, S-007, S-008, S-038).
func TestTC018_004_PrefixRouteAndForwardedPrefix(t *testing.T) {
	cases := []struct {
		name         string
		target       string
		clientPrefix string // "": none
		wantURI      string // "": 404 not_found, no request at the service
		wantPrefix   string // "": no X-Forwarded-Prefix
	}{
		{"/admin/doku/a/b?q=1", "/admin/doku/a/b?q=1", "", "/a/b?q=1", "/admin/doku"},
		{"/admin/doku/", "/admin/doku/", "", "/", "/admin/doku"},
		{"/admin/doku/a with /fremd from the client", "/admin/doku/a", "/fremd", "/a", "/admin/doku"},
		{"/api/a?q=1", "/api/a?q=1", "", "/api/a?q=1", ""},
		{"/api/a with /fremd from the client", "/api/a", "/fremd", "/api/a", ""},
		{"/api/q/%2F/x", "/api/q/%2F/x", "", "/api/q/%2F/x", ""},
		{"/admin/doku/q/%2F", "/admin/doku/q/%2F", "", "/q/%2F", "/admin/doku"},
		{"/admin/%64oku/a (prefix encoded otherwise)", "/admin/%64oku/a", "", "/a", "/admin/doku"},
		{"/api//a", "/api//a", "", "", ""},
		{"/api/%2E%2E%2Fa", "/api/%2E%2E%2Fa", "", "", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: a public prefix route GET /admin/doku/ and a public route GET /api/ without prefix, both to the
			// fake service
			s := support.NewGateway(t, support.WithRoutes(
				gateway.Route{Method: http.MethodGet, Path: "/admin/doku/", Upstream: support.UpstreamService, Public: true, StripPrefix: true},
				gateway.Route{Method: http.MethodGet, Path: "/api/", Upstream: support.UpstreamService, Public: true},
			))
			r := support.Request(http.MethodGet, tc.target, "", nil)
			if tc.clientPrefix != "" {
				r.Header.Set("X-Forwarded-Prefix", tc.clientPrefix)
			}

			// when
			w := s.Do(r)

			// then
			got := s.Service.Requests()
			if tc.wantURI == "" {
				if w.Code != http.StatusNotFound || !isError(w.Body.String(), "not_found") || len(got) != 0 {
					t.Fatalf("%d %q, service requests %d; want 404 not_found and none", w.Code, w.Body.String(), len(got))
				}
				return
			}
			if len(got) != 1 {
				t.Fatalf("status %d, service got %d requests, want one", w.Code, len(got))
			}
			if got[0].URI != tc.wantURI {
				t.Errorf("service got %q, want %q", got[0].URI, tc.wantURI)
			}
			if prefix := got[0].Header.Values("X-Forwarded-Prefix"); strings.Join(prefix, ",") != tc.wantPrefix {
				t.Errorf("X-Forwarded-Prefix %q, want %q", prefix, tc.wantPrefix)
			}
		})
	}
}

// 018 TC-007 — the own body limit of a route counts instead of the configured one (S-013).
func TestTC018_007_BodyLimitPerRoute(t *testing.T) {
	cases := []struct {
		name       string
		path       string
		size       int
		chunked    bool
		wantStatus int // 0: the service gets the whole body
	}{
		{"/gross/, 2048 bytes with length", "/gross/x", 2048, false, 0},
		{"/gross/, 2049 bytes with length", "/gross/x", 2049, false, http.StatusRequestEntityTooLarge},
		{"/gross/, 2049 bytes without length", "/gross/x", 2049, true, http.StatusRequestEntityTooLarge},
		{"/eng/, 513 bytes with length", "/eng/x", 513, false, http.StatusRequestEntityTooLarge},
		{"/klein/, 1025 bytes with length", "/klein/x", 1025, false, http.StatusRequestEntityTooLarge},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: configured limit 1 KiB; public routes POST /gross/ (own limit 2 KiB), POST /eng/ (512 bytes),
			// POST /klein/ (none)
			s := support.NewGateway(t, support.WithConfig(func(c *gateway.Config) { c.MaxBodyBytes = 1024 }), support.WithRoutes(
				gateway.Route{Method: http.MethodPost, Path: "/gross/", Upstream: support.UpstreamService, Public: true, MaxBodyBytes: new(int64(2048))},
				gateway.Route{Method: http.MethodPost, Path: "/eng/", Upstream: support.UpstreamService, Public: true, MaxBodyBytes: new(int64(512))},
				gateway.Route{Method: http.MethodPost, Path: "/klein/", Upstream: support.UpstreamService, Public: true},
			))
			var body io.Reader = bytes.NewReader(bytes.Repeat([]byte("a"), tc.size))
			if tc.chunked {
				body = hiddenLength{body}
			}

			// when
			w := s.Do(support.Request(http.MethodPost, tc.path, "", body))

			// then
			got := s.Service.Requests()
			if tc.wantStatus == 0 {
				if len(got) != 1 || len(got[0].Body) != tc.size {
					t.Fatalf("service did not get the whole body (status %d)", w.Code)
				}
				return
			}
			if w.Code != tc.wantStatus {
				t.Fatalf("status %d, want %d", w.Code, tc.wantStatus)
			}
			for _, r := range got {
				if !tc.chunked || len(r.Body) == tc.size {
					t.Fatalf("service got a request with %d bytes", len(r.Body))
				}
			}
		})
	}
}

// 056 TC-001 (ersetzt 018 TC-017) — a service gets the token only as bearer token, never the token cookie; a route
// without token and a public one get none, a route that passes Authorization gets the one of the client (S-001 to
// S-003, S-010).
func TestTC056_001_WhatTheServiceGets(t *testing.T) {
	const basic = "Basic dGVzdDp0ZXN0"
	foreign := "Bearer " + tokentest.Sign(tokentest.K1, tokentest.For(tokentest.Admin, tokentest.AdminSession))
	cases := []struct {
		name, path, authorization string
		want                      string // Authorization the service gets ("": none)
	}{
		{"signed-in", "/angemeldet/x", "", "Bearer " + support.StandardToken},
		{"signed-in, client sends a foreign token", "/angemeldet/x", foreign, "Bearer " + support.StandardToken},
		{"without token, client sends a foreign token", "/ohne/x", foreign, ""},
		{"passes Authorization, client sends basic", "/durch/x", basic, basic},
		{"passes Authorization, client sends none", "/durch/x", "", ""},
		{"public", "/offen/x", "", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: a route of each kind to the fake service; the standard token in the cookie, next to the cookie theme
			s := support.NewGateway(t, support.WithRoutes(
				gateway.Route{Method: http.MethodGet, Path: "/angemeldet/", Upstream: support.UpstreamService},
				gateway.Route{Method: http.MethodGet, Path: "/ohne/", Upstream: support.UpstreamService, WithoutToken: true},
				gateway.Route{Method: http.MethodGet, Path: "/durch/", Upstream: support.UpstreamService, PassAuthorization: true},
				gateway.Route{Method: http.MethodGet, Path: "/offen/", Upstream: support.UpstreamService, Public: true},
			))
			r := support.Request(http.MethodGet, tc.path, support.StandardToken, nil)
			r.Header.Set("Cookie", r.Header.Get("Cookie")+"; theme=dark")
			if tc.authorization != "" {
				r.Header.Set("Authorization", tc.authorization)
			}

			// when
			s.Do(r)

			// then
			got := s.Service.Requests()
			if len(got) != 1 {
				t.Fatalf("service got %d requests, want one", len(got))
			}
			if a := strings.Join(got[0].Header.Values("Authorization"), ","); a != tc.want {
				t.Errorf("Authorization %q, want %q", a, tc.want)
			}
			if c := strings.Join(got[0].Header.Values("Cookie"), "; "); c != "theme=dark" {
				t.Errorf("Cookie %q, want only theme", c)
			}
		})
	}
}

// 018 TC-020 — the body is forwarded before it has fully arrived (S-014).
func TestTC018_020_BodyForwardedBeforeItHasArrived(t *testing.T) {
	// given: a public route POST /upload/ with own limit 1 MiB to a fake service that tells when the first bytes arrive
	fake := support.NewStreamFake(t)
	s := support.NewGateway(t, support.WithRoutes(
		gateway.Route{Method: http.MethodPost, Path: "/upload/", Upstream: support.UpstreamService, Public: true, MaxBodyBytes: new(int64(1 << 20))},
	), support.WithConfig(func(c *gateway.Config) { c.Upstreams[support.UpstreamService] = mustParse(t, fake.Server.URL) }))
	body, client := io.Pipe()
	r := support.Request(http.MethodPost, "/upload/file", "", body)
	r.ContentLength = 1 << 20
	done := make(chan struct{})
	t.Cleanup(func() { _ = client.CloseWithError(io.ErrUnexpectedEOF); <-done })
	go func() { defer close(done); s.Do(r) }()

	// when: the client sends 64 KiB of the body and holds back the rest
	go func() { _, _ = client.Write(bytes.Repeat([]byte("a"), 64<<10)) }()

	// then
	select {
	case <-fake.FirstBytes:
	case <-time.After(5 * time.Second):
		t.Fatal("the service got no byte before the client sent the rest")
	}
}

// mustParse parses an address of a fake.
func mustParse(t *testing.T, raw string) *url.URL {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return u
}
