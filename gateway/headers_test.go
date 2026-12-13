package gateway_test

import (
	"net/http"
	"testing"

	"github.com/ingogascher/go-service-kit/gateway/internal/support"
)

// 015 TC-004 — every answer of the gateway carries nosniff and no-referrer; no-store unless the service names its
// own Cache-Control (S-006 to S-009, S-020).
func TestTC015_004_HeadersOnTheAnswersOfTheGateway(t *testing.T) {
	cases := []struct {
		name         string
		method, path string
		noToken      bool
		serviceDown  bool
		service      support.Answer
		auth         support.Answer
		wantCache    string
		wantStatus   int
		wantRetry    string
	}{
		{"GET /service-a (unnormalized, answer of the gateway)", http.MethodGet, "/service-a", false, false,
			support.Answer{}, support.Answer{}, "no-store", http.StatusNotFound, ""},
		{"GET /service-a/identity without token", http.MethodGet, examplePath, true, false,
			support.Answer{}, support.Answer{}, "no-store", http.StatusUnauthorized, ""},
		{"GET /service-a/identity, service-a unreachable", http.MethodGet, examplePath, false, true,
			support.Answer{}, support.Answer{}, "no-store", http.StatusBadGateway, ""},
		{"GET /service-a/identity, 200 without headers", http.MethodGet, examplePath, false, false,
			support.Answer{}, support.Answer{}, "no-store", http.StatusOK, ""},
		{"GET /service-a/identity, 200 with own values", http.MethodGet, examplePath, false, false,
			support.Answer{Status: http.StatusOK, Header: http.Header{
				"X-Content-Type-Options": {"foo"}, "Referrer-Policy": {"unsafe-url"}, "Cache-Control": {"max-age=60"},
			}}, support.Answer{}, "max-age=60", http.StatusOK, ""},
		{"GET /service-a/identity, 500 with private, max-age=5", http.MethodGet, examplePath, false, false,
			support.Answer{Status: http.StatusInternalServerError, Header: http.Header{"Cache-Control": {"private, max-age=5"}}},
			support.Answer{}, "private, max-age=5", http.StatusInternalServerError, ""},
		{"GET /service-a/identity, 200 with empty Cache-Control", http.MethodGet, examplePath, false, false,
			support.Answer{Status: http.StatusOK, Header: http.Header{"Cache-Control": {""}}},
			support.Answer{}, "no-store", http.StatusOK, ""},
		{"POST /auth/login, the auth fake answers 429 with Retry-After 600", http.MethodPost, loginPath, true, false,
			support.Answer{}, support.Answer{Status: http.StatusTooManyRequests, Header: http.Header{"Retry-After": {"600"}}},
			"no-store", http.StatusTooManyRequests, "600"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: the gateway with the fakes and the route table of the tests; the fakes answer as in the case
			s := support.NewGateway(t)
			s.Service.Answer, s.Auth.LoginAnswer = tc.service, tc.auth
			if tc.serviceDown {
				s.Service.Server.Close()
			}
			token := support.StandardToken
			if tc.noToken {
				token = ""
			}

			// when
			w := s.Do(support.Request(tc.method, tc.path, token, nil))

			// then
			if w.Code != tc.wantStatus {
				t.Fatalf("status %d, want %d", w.Code, tc.wantStatus)
			}
			for header, want := range map[string]string{
				"X-Content-Type-Options": "nosniff", "Referrer-Policy": "no-referrer", "Cache-Control": tc.wantCache,
			} {
				if got := w.Header().Values(header); len(got) != 1 || got[0] != want {
					t.Errorf("%s %q, want exactly once %q", header, got, want)
				}
			}
			if tc.wantRetry != "" && w.Header().Get("Retry-After") != tc.wantRetry {
				t.Errorf("Retry-After %q, want %q", w.Header().Get("Retry-After"), tc.wantRetry)
			}
		})
	}
}
