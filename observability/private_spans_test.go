package observability_test

import (
	"bytes"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"go.opentelemetry.io/otel"

	"github.com/ingogascher/go-service-kit/observability"
)

// 005 TC-020 — a trace tells the way of a request, not who asked for what: no address, no browser, no parameters (S-020).
func TestTC005_020_SpansWithoutPersonalData(t *testing.T) {
	// given: a collector, and a service that calls another one with parameters
	var sent bytes.Buffer
	collector := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { _, _ = io.Copy(&sent, r.Body) }))
	t.Cleanup(collector.Close)
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", collector.URL)
	before := otel.GetTracerProvider()
	t.Cleanup(func() { otel.SetTracerProvider(before) })
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	flush, err := observability.SetupTracing(t.Context(), logger, observability.Service{Name: "example", Environment: "test"}, os.Getenv)
	if err != nil {
		t.Fatal(err)
	}
	called := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(called.Close)
	service := observability.Middleware(logger, http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		request, _ := http.NewRequestWithContext(r.Context(), http.MethodGet, called.URL+"/called?topic=private-topic", nil)
		if answer, err := observability.Transport(nil).RoundTrip(request); err == nil {
			_ = answer.Body.Close()
		}
	}))
	request := httptest.NewRequest(http.MethodGet, "/asked?topic=private-topic", nil)
	request.RemoteAddr = "203.0.113.7:4711"
	request.Header.Set("User-Agent", "browser-of-a-person")

	// when
	service.ServeHTTP(httptest.NewRecorder(), request)

	// then
	if err := flush(t.Context()); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"/asked", "/called"} {
		if !bytes.Contains(sent.Bytes(), []byte(want)) {
			t.Errorf("the trace does not name %q", want)
		}
	}
	for _, private := range []string{"private-topic", "203.0.113.7", "browser-of-a-person"} {
		if bytes.Contains(sent.Bytes(), []byte(private)) {
			t.Errorf("the trace names %q", private)
		}
	}
}
