package jsonhttp_test

import (
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/ingogascher/go-service-kit/jsonhttp"
	"github.com/ingogascher/go-service-kit/tokencheck"
	"github.com/ingogascher/go-service-kit/tokencheck/tokentest"
)

// notesRouter is the router of a service as the module delivers it, with the route table of a notes service
// (GET /notizen/ as subtree, GET /notizen/{id} for every role) and handlers that count their calls; withBare adds
// GET /notizen.
func notesRouter(t *testing.T, withBare bool) (http.Handler, *atomic.Int32) {
	t.Helper()
	var calls atomic.Int32
	count := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		jsonhttp.Write(w, http.StatusOK, map[string]string{"note": "1"})
	})
	routes := []tokencheck.Route{
		{Pattern: "GET /notizen/", Roles: tokencheck.AllRoles, Handler: count},
		{Pattern: "GET /notizen/{id}", Roles: tokencheck.AllRoles, Handler: count},
	}
	if withBare {
		routes = append(routes, tokencheck.Route{Pattern: "GET /notizen", Roles: tokencheck.AllRoles, Handler: count})
	}
	v := tokencheck.NewVerifier(tokentest.NewSource(tokentest.K1), tokencheck.Config{Issuer: tokentest.Issuer, Now: tokentest.NewClock().Now})
	mux := jsonhttp.NewServeMux()
	if err := tokencheck.Register(mux, v, routes); err != nil {
		t.Fatalf("given: %v", err)
	}
	return mux, &calls
}

// isNotFoundJSON: 404, Content-Type application/json, body exactly {"error": "not_found"}, no Location.
func isNotFoundJSON(w *httptest.ResponseRecorder) bool {
	var body map[string]any
	return w.Code == http.StatusNotFound && w.Header().Get("Content-Type") == "application/json" &&
		json.Unmarshal(w.Body.Bytes(), &body) == nil && maps.Equal(body, map[string]any{"error": "not_found"}) &&
		w.Header().Get("Location") == ""
}

// 015 TC-008 — the router of the module answers an unnormalized path with a JSON 404 and runs no handler (S-018,
// S-019).
func TestTC015_008_UnnormalizedPathsInTheRouterOfTheServices(t *testing.T) {
	const (
		notFoundJSON = iota
		handlerRan
		healthOK
	)
	cases := []struct {
		name     string
		method   string
		path     string
		withBare bool
		want     int
	}{
		{"GET /notizen", http.MethodGet, "/notizen", false, notFoundJSON},
		{"POST /notizen", http.MethodPost, "/notizen", false, notFoundJSON},
		{"GET //notizen/1", http.MethodGet, "//notizen/1", false, notFoundJSON},
		{"GET /notizen/../healthz", http.MethodGet, "/notizen/../healthz", false, notFoundJSON},
		{"GET /notizen/./1", http.MethodGet, "/notizen/./1", false, notFoundJSON},
		{"GET /notizen/%2e%2e/healthz", http.MethodGet, "/notizen/%2e%2e/healthz", false, notFoundJSON},
		{"GET /notizen/1", http.MethodGet, "/notizen/1", false, handlerRan},
		{"GET /healthz", http.MethodGet, "/healthz", false, healthOK},
		{"GET /gibt-es-nicht", http.MethodGet, "/gibt-es-nicht", false, notFoundJSON},
		{"route table names GET /notizen; GET /notizen", http.MethodGet, "/notizen", true, handlerRan},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: the router of the module with the notes routes; anna's standard token
			router, calls := notesRouter(t, tc.withBare)
			r := httptest.NewRequest(tc.method, tc.path, nil)
			tokencheck.AddCookie(r, tokentest.Sign(tokentest.K1, tokentest.Standard()))
			w := httptest.NewRecorder()

			// when
			router.ServeHTTP(w, r)

			// then
			switch tc.want {
			case notFoundJSON:
				if !isNotFoundJSON(w) || calls.Load() != 0 {
					t.Fatalf("%d %q (Location %q, handler calls %d), want 404 JSON not_found, no handler",
						w.Code, w.Body.String(), w.Header().Get("Location"), calls.Load())
				}
			case handlerRan:
				if w.Code != http.StatusOK || calls.Load() != 1 {
					t.Fatalf("%d, handler calls %d, want 200 and the handler ran", w.Code, calls.Load())
				}
			case healthOK:
				var body map[string]any
				if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &body) != nil || !maps.Equal(body, map[string]any{"status": "ok"}) {
					t.Fatalf("%d %q, want 200 {\"status\": \"ok\"}", w.Code, w.Body.String())
				}
			}
		})
	}
}
