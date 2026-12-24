package gateway_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"

	"github.com/ingogascher/go-service-kit/tokencheck"

	"github.com/ingogascher/go-service-kit/gateway"
	"github.com/ingogascher/go-service-kit/gateway/internal/support"
)

// abortedService is the service of 052 TC-001 behind the gateway: /ordinary answers, /stream sends one message of an
// event stream and stays open, /silent never answers. reached gets a value per request.
func abortedService(t *testing.T) (*httptest.Server, <-chan struct{}) {
	t.Helper()
	reached := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reached <- struct{}{}
		switch r.URL.Path {
		case "/service-a/stream":
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte("data: 1\n\n"))
			_ = http.NewResponseController(w).Flush()
			<-r.Context().Done()
		case "/service-a/silent":
			<-r.Context().Done()
		}
	}))
	t.Cleanup(srv.Close)
	return srv, reached
}

// requestLines are the log lines of the finished requests and the lines of severity ERROR.
func requestLines(logs string) (requests []map[string]any, failures int) {
	for text := range strings.Lines(logs) {
		var l map[string]any
		if json.Unmarshal([]byte(text), &l) != nil {
			continue
		}
		if l["severity_text"] == "ERROR" {
			failures++
		}
		if l["message"] == "request" {
			requests = append(requests, l)
		}
	}
	return requests, failures
}

// 052 TC-001 — one log line and one named span per request, also for one the client breaks off (S-001 to S-004).
func TestTC052_001_LogLineAndSpanOfEveryRequest(t *testing.T) {
	cases := []struct {
		name, path string
		serviceUp  bool
		breakOff   string // "" no, "message" after the first message, "silence" before the service answers
		status     float64
		aborted    bool
		failures   int
		spanError  bool
	}{
		{"answered", "/service-a/ordinary", true, "", 200, false, 0, false},
		{"live channel, client closes after a message", "/service-a/stream", true, "message", 200, true, 0, false},
		{"client leaves before the answer", "/service-a/silent", true, "silence", 499, true, 0, false},
		{"service unreachable, client waits", "/service-a/ordinary", false, "", 502, false, 1, true},
		{"client delivers its body too slowly, but waits", "/service-a/slow-body", true, "", 400, false, 0, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: a gateway on a real server, behind it a service that behaves like the case
			spans := tracetest.NewSpanRecorder()
			before := otel.GetTracerProvider()
			otel.SetTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(spans)))
			t.Cleanup(func() { otel.SetTracerProvider(before) })
			service, reached := abortedService(t)
			if !tc.serviceUp {
				service.Close()
			}
			setup := support.NewGateway(t, support.WithConfig(func(c *gateway.Config) {
				c.Upstreams[support.UpstreamService] = mustParse(t, service.URL)
			}))
			front := httptest.NewUnstartedServer(setup.Handler)
			front.Config.ReadTimeout = shortReadTimeout
			front.Start()
			ctx, leave := context.WithCancel(t.Context())
			defer leave()
			r := requestTo(ctx, front.URL+tc.path)
			tokencheck.AddCookie(r, tokenOf(tokencheck.RoleUser))

			// when: a client sends the request of the case
			sendAndLeave(t, front.Client(), r, tc.breakOff, reached, leave)

			// then: one log line of the request with route and duration, one server span named after the route
			front.Close() // waits for the end of the request
			requests, failures := requestLines(setup.Logs.String())
			if len(requests) != 1 || failures != tc.failures {
				t.Fatalf("%d lines of the request, %d errors, want 1 and %d:\n%s", len(requests), failures, tc.failures, setup.Logs)
			}
			line := requests[0]
			attributes, _ := line["attributes"].(map[string]any)
			aborted, _ := attributes["client.aborted"].(bool)
			if _, ok := attributes["http.server.request.duration"].(float64); !ok || line["http.route"] != "/service-a/" ||
				line["severity_text"] != "INFO" || line["http.response.status_code"] != tc.status || aborted != tc.aborted {
				t.Errorf("line %v, want INFO, route /service-a/, a duration, status %v, client.aborted %v", line, tc.status, tc.aborted)
			}
			server := serverSpans(spans)
			if len(server) != 1 || server[0].Name() != r.Method+" /service-a/" || (server[0].Status().Code == codes.Error) != tc.spanError {
				t.Errorf("server spans %v, want one %s /service-a/, error %v", server, r.Method, tc.spanError)
			}
		})
	}
}

// requestTo is a GET without a body; for a path that ends with /slow-body a POST whose body never comes to its end.
func requestTo(ctx context.Context, address string) *http.Request {
	r, _ := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if strings.HasSuffix(address, "/slow-body") {
		body, _ := io.Pipe()
		r, _ = http.NewRequestWithContext(ctx, http.MethodPost, address, body)
		r.Header.Set("Origin", support.ProjectURL)
	}
	return r
}

// sendAndLeave sends the request; the client leaves after the first message ("message"), before the service answers
// ("silence") or reads the answer to its end ("").
func sendAndLeave(t *testing.T, client *http.Client, r *http.Request, breakOff string, reached <-chan struct{}, leave func()) {
	t.Helper()
	if breakOff == "silence" {
		go func() { <-reached; leave() }()
	}
	resp, err := client.Do(r)
	if errors.Is(err, context.Canceled) {
		return
	}
	if err != nil {
		t.Fatalf("GET %s: %v", r.URL.Path, err)
	}
	if breakOff == "message" {
		_, _ = resp.Body.Read(make([]byte, 16))
		leave()
	}
	_ = resp.Body.Close()
}

func serverSpans(spans *tracetest.SpanRecorder) []sdktrace.ReadOnlySpan {
	var out []sdktrace.ReadOnlySpan
	for _, s := range spans.Ended() {
		if s.SpanKind() == trace.SpanKindServer {
			out = append(out, s)
		}
	}
	return out
}
