package gateway_test

import (
	"net/http"
	"testing"

	"github.com/ingogascher/go-service-kit/tokencheck"

	"github.com/ingogascher/go-service-kit/gateway"
	"github.com/ingogascher/go-service-kit/gateway/internal/support"
)

// 018 TC-024 — an encoded slash chooses no other route than the decoded path would (S-038, S-042).
func TestTC018_024_EncodedSlashChoosesNoOtherRoute(t *testing.T) {
	cases := []struct {
		name        string
		path        string
		tokenRole   tokencheck.Role
		wantStatus  int
		wantReached string // "": the service gets no request
	}{
		{"/svc/admin%2Fx, token user", "/svc/admin%2Fx", tokencheck.RoleUser, http.StatusNotFound, ""},
		{"/svc/admin%2fx, token admin", "/svc/admin%2fx", tokencheck.RoleAdmin, http.StatusNotFound, ""},
		{"/svc/a%2Fb, token user", "/svc/a%2Fb", tokencheck.RoleUser, http.StatusOK, "/svc/a%2Fb"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: a signed-in route /svc/ and a route /svc/admin/ for the role admin, both to the fake service
			s := support.NewGateway(t, support.WithRoutes(
				gateway.Route{Method: http.MethodGet, Path: "/svc/", Upstream: support.UpstreamService},
				gateway.Route{Method: http.MethodGet, Path: "/svc/admin/", Upstream: support.UpstreamService,
					Roles: []tokencheck.Role{tokencheck.RoleAdmin}},
			))

			// when: a GET request to the path of the case with the token of the case
			w := s.Do(support.Request(http.MethodGet, tc.path, tokenOf(tc.tokenRole), nil))

			// then
			got := s.Service.Requests()
			if w.Code != tc.wantStatus {
				t.Fatalf("status %d, want %d", w.Code, tc.wantStatus)
			}
			if tc.wantReached == "" {
				if len(got) != 0 {
					t.Fatalf("service got %d requests, want none", len(got))
				}
				if !isError(w.Body.String(), "not_found") {
					t.Fatalf("body %q, want {\"error\": \"not_found\"}", w.Body.String())
				}
				return
			}
			if len(got) != 1 || got[0].URI != tc.wantReached {
				t.Fatalf("service got %v, want one request to %s", got, tc.wantReached)
			}
		})
	}
}
