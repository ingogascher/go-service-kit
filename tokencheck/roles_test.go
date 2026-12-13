package tokencheck_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ingogascher/go-service-kit/jsonhttp"
	"github.com/ingogascher/go-service-kit/tokencheck"
	"github.com/ingogascher/go-service-kit/tokencheck/tokentest"
)

// projectRoles is the role set of the test project.
var projectRoles = []tokencheck.Role{tokencheck.RoleAdmin, tokencheck.RoleUser, "editor"}

// verifierOf is a verifier that knows K1, with the role set given (nil: the default).
func verifierOf(t *testing.T, roles []tokencheck.Role) *tokencheck.Verifier {
	t.Helper()
	clock := tokentest.NewClock()
	v := tokencheck.NewVerifier(tokentest.NewSource(tokentest.K1), tokencheck.Config{Issuer: tokentest.Issuer, Roles: roles, Now: clock.Now})
	if err := v.LoadKeys(context.Background()); err != nil {
		t.Fatalf("given: keys not loaded: %v", err)
	}
	return v
}

// ok is a handler that answers 200.
var ok = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })

// 012 TC-013 — a service does not start with an open or contradictory route table (S-022, S-014).
func TestTC012_013_NoStartWithOpenOrContradictoryRouteTable(t *testing.T) {
	a := tokencheck.Route{Pattern: "GET /a", Public: true, Handler: ok}
	cases := []struct {
		name    string
		routes  []tokencheck.Route
		wantErr []string // nil: registered
	}{
		{"GET /a public, GET /b with editor", []tokencheck.Route{a, {Pattern: "GET /b", Roles: []tokencheck.Role{"editor"}, Handler: ok}}, nil},
		{"GET /b without marking", []tokencheck.Route{a, {Pattern: "GET /b", Handler: ok}}, []string{"GET /b"}},
		{"GET /b public and with admin", []tokencheck.Route{a, {Pattern: "GET /b", Public: true, Roles: []tokencheck.Role{tokencheck.RoleAdmin}, Handler: ok}}, []string{"GET /b"}},
		{"GET /b with guest (not in the set)", []tokencheck.Route{a, {Pattern: "GET /b", Roles: []tokencheck.Role{tokencheck.RoleGuest}, Handler: ok}}, []string{"GET /b", "guest"}},
		{"GET /b twice", []tokencheck.Route{a, {Pattern: "GET /b", Public: true, Handler: ok}, {Pattern: "GET /b", Public: true, Handler: ok}}, []string{"GET /b"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: the role set of the test project; the route table of the case
			v := verifierOf(t, projectRoles)
			mux := jsonhttp.NewServeMux()

			// when: the table is registered
			var err error
			func() {
				defer func() {
					if p := recover(); p != nil {
						t.Fatalf("panic instead of an error: %v", p)
					}
				}()
				err = tokencheck.Register(mux, v, tc.routes)
			}()

			// then
			if tc.wantErr == nil {
				if err != nil {
					t.Fatalf("not registered: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("registered, want an error naming %v", tc.wantErr)
			}
			for _, want := range tc.wantErr {
				if !strings.Contains(err.Error(), want) {
					t.Fatalf("error %v, want one naming %s", err, want)
				}
			}
		})
	}
}

// 012 TC-014 — a public route of a service without a token check (S-021).
func TestTC012_014_PublicRouteWithoutTokenCheck(t *testing.T) {
	cases := []struct {
		name       string
		path       string
		cookie     string
		wantStatus int
	}{
		{"GET /a, no cookie", "/a", "", http.StatusOK},
		{"GET /a, token signed with KX", "/a", tokentest.Sign(tokentest.KX, tokentest.Standard()), http.StatusOK},
		{"GET /b, no cookie", "/b", "", http.StatusUnauthorized},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: a service with GET /a public and GET /b for all roles; the cookie of the case
			mux := jsonhttp.NewServeMux()
			if err := tokencheck.Register(mux, verifierOf(t, nil), []tokencheck.Route{
				{Pattern: "GET /a", Public: true, Handler: ok},
				{Pattern: "GET /b", Roles: tokencheck.AllRoles, Handler: ok},
			}); err != nil {
				t.Fatalf("given: %v", err)
			}
			w := httptest.NewRecorder()

			// when: a request to the route
			mux.ServeHTTP(w, request(http.MethodGet, tc.path, tc.cookie, ""))

			// then
			if w.Code != tc.wantStatus {
				t.Fatalf("status %d, want %d", w.Code, tc.wantStatus)
			}
		})
	}
}

// 012 TC-017 — the token check takes only roles of the set (S-026, S-014).
func TestTC012_017_TokenCheckOnlyWithRolesOfTheSet(t *testing.T) {
	cases := []struct {
		role      string
		wantValid bool
	}{
		{"editor", true},
		{"guest", false},
	}
	for _, tc := range cases {
		t.Run(tc.role, func(t *testing.T) {
			// given: the token check with the role set of the test project; the standard token with the role of the case
			v := verifierOf(t, projectRoles)
			token := tokentest.Sign(tokentest.K1, tokentest.Standard().With("role", tc.role))
			handler := tokencheck.RequireRoles(v, projectRoles...)(ok)
			w := httptest.NewRecorder()

			// when: the token is checked
			handler.ServeHTTP(w, request(http.MethodGet, "/", token, ""))

			// then
			if valid := w.Code == http.StatusOK; valid != tc.wantValid || (!tc.wantValid && w.Code != http.StatusUnauthorized) {
				t.Fatalf("status %d, want valid %v (else 401)", w.Code, tc.wantValid)
			}
		})
	}
}

// 012 TC-025 — own claims only from the verified token (S-032).
func TestTC012_025_OwnClaimsOnlyFromTheVerifiedToken(t *testing.T) {
	// given: the standard token with tenant nord; the request also carries the header X-Tenant: sued
	v := verifierOf(t, nil)
	r := request(http.MethodGet, "/", tokentest.Sign(tokentest.K1, tokentest.Standard().With("tenant", "nord")), "")
	r.Header.Set("X-Tenant", "sued")
	var tenant any
	handler := tokencheck.RequireRoles(v, tokencheck.AllRoles...)(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		id, _ := tokencheck.IdentityFrom(r.Context())
		tenant, _ = id.Claim("tenant")
	}))

	// when: a service reads tenant of the verified request
	handler.ServeHTTP(httptest.NewRecorder(), r)

	// then
	if tenant != "nord" {
		t.Fatalf("tenant %v, want nord", tenant)
	}
}
