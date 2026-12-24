package service_test

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"go.opentelemetry.io/otel"

	"github.com/ingogascher/go-service-kit/messaging/messagingtest"
	"github.com/ingogascher/go-service-kit/service"
	"github.com/ingogascher/go-service-kit/service/servicetest"
)

// 052 TC-002 — messages of OpenTelemetry itself follow the log contract (S-005).
func TestTC052_002_TelemetryErrorsInTheLog(t *testing.T) {
	for _, reachable := range []bool{false, true} {
		name := map[bool]string{false: "collector unreachable", true: "collector reachable"}[reachable]
		t.Run(name, func(t *testing.T) {
			// given: a started service whose collector is reachable or not, and an ended span
			collector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) }))
			t.Cleanup(collector.Close)
			if !reachable {
				collector.Close()
			}
			t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", collector.URL)
			t.Setenv("OTEL_EXPORTER_OTLP_TIMEOUT", "500")
			env := servicetest.Standard("").With("OTEL_TRACES_EXPORTER", "otlp")
			before := otel.GetTracerProvider()
			t.Cleanup(func() { otel.SetTracerProvider(before) })
			logs := &messagingtest.Logs{}
			setup, err := service.FromEnv(t.Context(), env.Getenv, logs, nil)
			if err != nil {
				t.Fatalf("given: %v", err)
			}
			_, span := otel.Tracer("test").Start(t.Context(), "work")
			span.End()

			// when: the service hands over its spans
			setup.Close()

			// then: without a collector one line WARN after the log contract, with it none
			telemetry := messagingtest.Event("telemetry.failed")
			messagingtest.Eventually(time.Second, func() bool { return reachable || logs.Count(telemetry) > 0 })
			lines := 0
			for _, l := range logs.Lines() {
				if !telemetry(l) {
					continue
				}
				lines++
				if f := l.Fields; f["severity_text"] != "WARN" || f["service.name"] == nil || f["deployment.environment.name"] == nil || f["exception.message"] == nil {
					t.Errorf("line %v, want WARN with service, environment and exception.message", l.Raw)
				}
			}
			if want := map[bool]int{false: 1, true: 0}[reachable]; lines != want {
				t.Errorf("%d lines telemetry.failed, want %d:\n%s", lines, want, logs)
			}
		})
	}
}
