// Package observability gives a Go service the log contract and traces: one JSON line per entry on stdout after
// schemas/logs/log-entry.v1.schema.json, a log line per request, and traces per OTLP to the collector (OpenTelemetry,
// configured by the standard OTEL_* variables the compose file sets).
package observability

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"

	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.37.0"
)

// Service is where a log line comes from (service.name, service.version, deployment.environment.name).
type Service struct {
	Name        string
	Version     string
	Environment string
}

// ServiceFromEnv reads OTEL_SERVICE_NAME and OTEL_RESOURCE_ATTRIBUTES (service.version,
// deployment.environment.name). A missing name or environment is an error: the service does not start without them.
func ServiceFromEnv(getenv func(string) string) (Service, error) {
	s := Service{Name: getenv("OTEL_SERVICE_NAME"), Version: "dev"}
	for _, pair := range strings.Split(getenv("OTEL_RESOURCE_ATTRIBUTES"), ",") {
		key, value, _ := strings.Cut(strings.TrimSpace(pair), "=")
		switch key {
		case "service.version":
			if value != "" {
				s.Version = value
			}
		case "deployment.environment.name":
			s.Environment = value
		}
	}
	var missing []string
	if s.Name == "" {
		missing = append(missing, "OTEL_SERVICE_NAME")
	}
	if s.Environment == "" {
		missing = append(missing, "OTEL_RESOURCE_ATTRIBUTES (deployment.environment.name)")
	}
	if len(missing) > 0 {
		return s, fmt.Errorf("missing setting: %s", strings.Join(missing, ", "))
	}
	return s, nil
}

// NewLogger writes log lines after the log contract. Known fields (event.name, user.id, http.*, url.path, exception.*)
// go to their place, everything else under attributes.
func NewLogger(w io.Writer, s Service) *slog.Logger {
	return slog.New(newHandler(w, s))
}

// SetupTracing installs the OTLP trace exporter and the W3C propagator; the returned function flushes and stops it.
// OTEL_TRACES_EXPORTER=none (tests) installs only the propagator.
func SetupTracing(ctx context.Context, s Service, getenv func(string) string) (func(context.Context) error, error) {
	otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(propagation.TraceContext{}, propagation.Baggage{}))
	if getenv("OTEL_TRACES_EXPORTER") == "none" {
		return func(context.Context) error { return nil }, nil
	}
	exporter, err := otlptracehttp.New(ctx)
	if err != nil {
		return nil, fmt.Errorf("tracing: %w", err)
	}
	res := resource.NewWithAttributes(semconv.SchemaURL,
		semconv.ServiceName(s.Name), semconv.ServiceVersion(s.Version), semconv.DeploymentEnvironmentName(s.Environment))
	provider := sdktrace.NewTracerProvider(sdktrace.WithBatcher(exporter), sdktrace.WithResource(res))
	otel.SetTracerProvider(provider)
	return provider.Shutdown, nil
}

// statusRecorder keeps the status of a response.
type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (s *statusRecorder) WriteHeader(status int) {
	if s.status == 0 {
		s.status = status
	}
	s.ResponseWriter.WriteHeader(status)
}

func (s *statusRecorder) Write(b []byte) (int, error) {
	if s.status == 0 {
		s.status = http.StatusOK
	}
	return s.ResponseWriter.Write(b)
}

func (s *statusRecorder) Unwrap() http.ResponseWriter { return s.ResponseWriter }

var methods = map[string]bool{"GET": true, "HEAD": true, "POST": true, "PUT": true, "PATCH": true, "DELETE": true,
	"OPTIONS": true, "CONNECT": true, "TRACE": true}

// Middleware starts a span per request (or continues the caller's trace) and writes one log line per request with
// method, route, path and status — never the query string.
func Middleware(logger *slog.Logger, next http.Handler) http.Handler {
	logged := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := &statusRecorder{ResponseWriter: w}
		next.ServeHTTP(rec, r)
		if rec.status == 0 {
			rec.status = http.StatusOK
		}
		method := r.Method
		if !methods[method] {
			method = "_OTHER"
		}
		attrs := []any{slog.String("http.request.method", method), slog.String("url.path", r.URL.Path),
			slog.Int("http.response.status_code", rec.status)}
		if route := Route(r); route != "" {
			attrs = append(attrs, slog.String("http.route", route))
		}
		logger.InfoContext(r.Context(), "request", attrs...)
	})
	// otelhttp asks for the name twice: at the start and, once the ServeMux has matched a route, again.
	return otelhttp.NewHandler(logged, "http.server", otelhttp.WithSpanNameFormatter(func(_ string, r *http.Request) string {
		if route := Route(r); route != "" {
			return r.Method + " " + route
		}
		return r.Method
	}))
}

// Route is the route pattern the ServeMux matched (without method), "" if none.
func Route(r *http.Request) string {
	pattern := r.Pattern
	if _, path, found := strings.Cut(pattern, " "); found {
		pattern = path
	}
	if !strings.HasPrefix(pattern, "/") {
		return ""
	}
	return pattern
}

// maxIdleConnsPerHost keeps enough open connections to each called service for concurrent requests.
// http.DefaultTransport keeps only 2: under load every further request opens a new connection, until the ports run
// out.
const maxIdleConnsPerHost = 100

// pooled is the shared transport of the outgoing calls: http.DefaultTransport (proxy, dial and TLS settings) with
// more open connections per called service.
var pooled = func() *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.MaxIdleConnsPerHost = maxIdleConnsPerHost
	t.MaxIdleConns = 4 * maxIdleConnsPerHost // a service calls a handful of others
	return t
}()

// Transport is an HTTP transport that carries the trace to the called service; without a base it uses the shared
// transport that keeps connections open (up to 100 per called service).
func Transport(base http.RoundTripper) http.RoundTripper {
	if base == nil {
		base = pooled
	}
	return otelhttp.NewTransport(base)
}

// Error logs an error with its exception fields.
func Error(ctx context.Context, logger *slog.Logger, msg string, err error, attrs ...any) {
	if err == nil {
		err = errors.New(msg)
	}
	attrs = append(attrs, slog.String("exception.type", fmt.Sprintf("%T", err)), slog.String("exception.message", err.Error()))
	logger.ErrorContext(ctx, msg, attrs...)
}
