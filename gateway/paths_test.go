package gateway_test

import (
	"encoding/json"
	"maps"
	"net/http"
	"testing"

	"github.com/ingogascher/go-service-kit/gateway/internal/support"
)

// 015 TC-007 — the gateway answers an unnormalized path with a JSON 404 and reaches no service (S-017, S-019).
func TestTC015_007_UnnormalizedPathsInTheGateway(t *testing.T) {
	cases := []struct {
		name         string
		path         string
		wantNotFound bool
	}{
		{"GET /service-a", "/service-a", true},
		{"GET /service-a/%2e%2e/auth/users", "/service-a/%2e%2e/auth/users", true},
		{"GET /service-a/identity", examplePath, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: the gateway with the fakes, which count every request reaching them; a valid token
			s := support.NewGateway(t)

			// when
			w := s.Do(support.Request(http.MethodGet, tc.path, support.StandardToken, nil))

			// then
			if !tc.wantNotFound {
				if w.Code != http.StatusOK || len(s.Service.Requests()) != 1 {
					t.Fatalf("status %d, service requests %d, want the request at service-a", w.Code, len(s.Service.Requests()))
				}
				return
			}
			var body map[string]any
			if w.Code != http.StatusNotFound || w.Header().Get("Content-Type") != "application/json" ||
				json.Unmarshal(w.Body.Bytes(), &body) != nil || !maps.Equal(body, map[string]any{"error": "not_found"}) {
				t.Fatalf("%d %s %q, want 404 application/json {\"error\": \"not_found\"}", w.Code, w.Header().Get("Content-Type"), w.Body.String())
			}
			if loc := w.Header().Get("Location"); loc != "" {
				t.Errorf("Location %q, want none", loc)
			}
			if reachedAny(s) {
				t.Error("a fake service was reached")
			}
		})
	}
}
