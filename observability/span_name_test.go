package observability_test

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/ingogascher/go-service-kit/observability"
)

// 047 TC-003 — the span of a request is named after its route, so dashboards can tell health checks from requests (S-003).
func TestTC047_003_SpanNamedAfterRoute(t *testing.T) {
	cases := []struct{ path, want string }{
		{"/healthz", "GET /healthz"},
		{"/bestellungen/42", "GET /bestellungen/{id}"},
		{"/unbekannt", "GET"},
	}
	for _, tc := range cases {
		t.Run(tc.path, func(t *testing.T) {
			// given: a service with two routes behind the shared middleware
			spans := tracetest.NewSpanRecorder()
			before := otel.GetTracerProvider()
			otel.SetTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(spans)))
			t.Cleanup(func() { otel.SetTracerProvider(before) })
			mux := http.NewServeMux()
			mux.HandleFunc("GET /healthz", func(http.ResponseWriter, *http.Request) {})
			mux.HandleFunc("GET /bestellungen/{id}", func(http.ResponseWriter, *http.Request) {})
			service := observability.Middleware(slog.New(slog.NewTextHandler(io.Discard, nil)), mux)

			// when
			service.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, tc.path, nil))

			// then
			ended := spans.Ended()
			if len(ended) != 1 || ended[0].Name() != tc.want {
				t.Fatalf("spans %v, want one named %q", names(ended), tc.want)
			}
		})
	}
}

func names(spans []sdktrace.ReadOnlySpan) []string {
	out := make([]string, 0, len(spans))
	for _, s := range spans {
		out = append(out, s.Name())
	}
	return out
}
