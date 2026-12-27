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
	"os"
	"strings"
	"sync"
	"time"

	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.37.0"
	"go.opentelemetry.io/otel/trace"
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
// A span leaves the service without address, browser and parameters of a request.
// What OpenTelemetry itself reports (a collector out of reach) goes to the logger as a warning.
// OTEL_TRACES_EXPORTER=none (tests) installs only the propagator.
func SetupTracing(ctx context.Context, logger *slog.Logger, s Service, getenv func(string) string) (func(context.Context) error, error) {
	otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(propagation.TraceContext{}, propagation.Baggage{}))
	if getenv("OTEL_TRACES_EXPORTER") == "none" {
		return func(context.Context) error { return nil }, nil
	}
	otel.SetErrorHandler(otel.ErrorHandlerFunc(func(err error) {
		logger.Warn("telemetry failed", "event.name", "telemetry.failed", "exception.type", fmt.Sprintf("%T", err), //nolint:sloglint // no request
			"exception.message", err.Error())
	}))
	exporter, err := otlptracehttp.New(ctx)
	if err != nil {
		return nil, fmt.Errorf("tracing: %w", err)
	}
	res := resource.NewWithAttributes(semconv.SchemaURL,
		semconv.ServiceName(s.Name), semconv.ServiceVersion(s.Version), semconv.DeploymentEnvironmentName(s.Environment))
	provider := sdktrace.NewTracerProvider(sdktrace.WithBatcher(privateExporter{exporter}), sdktrace.WithResource(res))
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

// requestStateKey is the context key of the requestState.
type requestStateKey struct{}

// requestState is what the middleware learns about a request beyond its context.
type requestState struct {
	aborted bool         // the handler broke off its answer (http.ErrAbortHandler)
	body    *trackedBody // nil: the request has none
}

// trackedBody notes that the client did not deliver the body in time (read timeout of the server). net/http cancels
// the context of the request then, too, as if the client had left; it does so within Read, hence the lock.
type trackedBody struct {
	io.ReadCloser
	mu      sync.Mutex
	tooSlow bool
}

func (b *trackedBody) Read(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	n, err := b.ReadCloser.Read(p)
	if errors.Is(err, os.ErrDeadlineExceeded) {
		b.tooSlow = true
	}
	return n, err
}

func (b *trackedBody) timedOut() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.tooSlow
}

// Middleware starts a span per request (or continues the caller's trace) and writes one log line per request with
// method, route, path, status and duration — never the query string. A request that is broken off gets both as well:
// the panic of a handler that breaks off its answer (http.ErrAbortHandler, the reverse proxy does so when the client
// leaves) passes the span only after it has its name and status.
func Middleware(logger *slog.Logger, next http.Handler) http.Handler {
	traced := otelhttp.NewHandler(logRequests(logger, next), "http.server", otelhttp.WithSpanNameFormatter(spanName))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		state := &requestState{}
		traced.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), requestStateKey{}, state)))
		if state.aborted {
			panic(http.ErrAbortHandler) // the server closes the connection: the client sees an incomplete answer
		}
	})
}

// spanName is method and matched route. otelhttp asks for it twice: at the start and, once the ServeMux has matched a
// route, again.
func spanName(_ string, r *http.Request) string {
	if route := Route(r); route != "" {
		return r.Method + " " + route
	}
	return r.Method
}

// logRequests writes the log line of each request once it ends, whatever ends it.
func logRequests(logger *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w}
		state, _ := r.Context().Value(requestStateKey{}).(*requestState) // set by Middleware
		if r.Body != nil && r.Body != http.NoBody {
			state.body = &trackedBody{ReadCloser: r.Body}
			r.Body = state.body
		}
		defer func() {
			switch failure := recover(); failure {
			case nil:
			case http.ErrAbortHandler:
				state.aborted = true
			default: // the span records the panic itself, but gets its name only from a handler that returns
				if rec.status == 0 {
					rec.status = http.StatusInternalServerError
				}
				trace.SpanFromContext(r.Context()).SetName(spanName("", r))
				defer panic(failure)
			}
			logRequest(logger, r, rec, time.Since(start))
		}()
		next.ServeHTTP(rec, r)
	})
}

// logRequest writes the log line of an ended request; client.aborted marks one its client left.
func logRequest(logger *slog.Logger, r *http.Request, rec *statusRecorder, duration time.Duration) {
	if rec.status == 0 {
		rec.status = http.StatusOK
	}
	method := r.Method
	if !methods[method] {
		method = "_OTHER"
	}
	attrs := []any{slog.String("http.request.method", method), slog.String("url.path", r.URL.Path),
		slog.Int("http.response.status_code", rec.status), slog.Float64("http.server.request.duration", duration.Seconds())}
	if route := Route(r); route != "" {
		attrs = append(attrs, slog.String("http.route", route))
	}
	if ClientLeft(r) {
		attrs = append(attrs, slog.Bool("client.aborted", true))
	}
	logger.InfoContext(r.Context(), "request", attrs...)
}

// ClientLeft tells whether the client of a running request behind Middleware has closed its connection; one that only
// delivers its body too slowly is still there.
func ClientLeft(r *http.Request) bool {
	if !errors.Is(r.Context().Err(), context.Canceled) {
		return false
	}
	state, _ := r.Context().Value(requestStateKey{}).(*requestState)
	return state == nil || state.body == nil || !state.body.timedOut()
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
