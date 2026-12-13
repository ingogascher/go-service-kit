package observability

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"sync"
	"time"

	"go.opentelemetry.io/otel/trace"
)

// topLevel are the fields of the log contract an attribute may fill directly; everything else goes to attributes.
var topLevel = map[string]bool{
	"event.name": true, "user.id": true, "exception.type": true, "exception.message": true, "exception.stacktrace": true,
	"http.request.method": true, "http.route": true, "url.path": true, "http.response.status_code": true,
	"messaging.message.id": true, "messaging.destination.name": true, "code.function.name": true,
	"code.file.path": true, "code.line.number": true, "thread.name": true,
}

// handler is a slog handler that writes one JSON line per entry after the log contract.
type handler struct {
	mu      *sync.Mutex
	w       io.Writer
	service Service
	attrs   []slog.Attr
	group   string
}

func newHandler(w io.Writer, s Service) *handler {
	return &handler{mu: &sync.Mutex{}, w: w, service: s}
}

func (h *handler) Enabled(_ context.Context, level slog.Level) bool { return level >= slog.LevelInfo }

func (h *handler) WithAttrs(attrs []slog.Attr) slog.Handler {
	c := *h
	c.attrs = append(append([]slog.Attr(nil), h.attrs...), h.qualify(attrs)...)
	return &c
}

func (h *handler) WithGroup(name string) slog.Handler {
	c := *h
	c.group = h.prefixed(name)
	return &c
}

func (h *handler) prefixed(key string) string {
	if h.group == "" {
		return key
	}
	return h.group + "." + key
}

func (h *handler) qualify(attrs []slog.Attr) []slog.Attr {
	out := make([]slog.Attr, 0, len(attrs))
	for _, a := range attrs {
		out = append(out, slog.Attr{Key: h.prefixed(a.Key), Value: a.Value})
	}
	return out
}

// severity maps a slog level to the OpenTelemetry severity.
func severity(level slog.Level) (string, int) {
	switch {
	case level >= slog.LevelError:
		return "ERROR", 17
	case level >= slog.LevelWarn:
		return "WARN", 13
	case level >= slog.LevelInfo:
		return "INFO", 9
	default:
		return "DEBUG", 5
	}
}

func (h *handler) Handle(ctx context.Context, r slog.Record) error {
	text, number := severity(r.Level)
	t := r.Time
	if t.IsZero() {
		t = time.Now()
	}
	entry := map[string]any{
		"timestamp":                   t.UTC().Format("2006-01-02T15:04:05.000Z07:00"),
		"severity_text":               text,
		"severity_number":             number,
		"message":                     nonEmpty(r.Message),
		"service.name":                h.service.Name,
		"service.version":             h.service.Version,
		"deployment.environment.name": h.service.Environment,
	}
	if sc := trace.SpanContextFromContext(ctx); sc.IsValid() {
		entry["trace_id"] = sc.TraceID().String()
		entry["span_id"] = sc.SpanID().String()
		entry["trace_flags"] = sc.TraceFlags().String()
	}
	attributes := map[string]any{}
	add := func(a slog.Attr) {
		a.Value = a.Value.Resolve()
		if a.Key == "" {
			return
		}
		if topLevel[a.Key] {
			entry[a.Key] = topValue(a.Value)
			return
		}
		attributes[a.Key] = attrValue(a.Value)
	}
	for _, a := range h.attrs {
		add(a)
	}
	r.Attrs(func(a slog.Attr) bool {
		for _, q := range h.qualify(flatten(a)) {
			add(q)
		}
		return true
	})
	if len(attributes) > 0 {
		entry["attributes"] = attributes
	}
	line, err := json.Marshal(entry)
	if err != nil {
		return err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	_, err = h.w.Write(append(line, '\n'))
	return err
}

// flatten turns a group attribute into dotted keys.
func flatten(a slog.Attr) []slog.Attr {
	if a.Value.Kind() != slog.KindGroup {
		return []slog.Attr{a}
	}
	var out []slog.Attr
	for _, inner := range a.Value.Group() {
		for _, f := range flatten(inner) {
			key := f.Key
			if a.Key != "" {
				key = a.Key + "." + key
			}
			out = append(out, slog.Attr{Key: key, Value: f.Value})
		}
	}
	return out
}

func nonEmpty(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

// topValue keeps integers as numbers (status code, line number), everything else as text.
func topValue(v slog.Value) any {
	switch v.Kind() {
	case slog.KindInt64:
		return v.Int64()
	case slog.KindUint64:
		return v.Uint64()
	default:
		return v.String()
	}
}

// attrValue is a string, number or boolean, as the log contract allows.
func attrValue(v slog.Value) any {
	switch v.Kind() {
	case slog.KindBool:
		return v.Bool()
	case slog.KindInt64:
		return v.Int64()
	case slog.KindUint64:
		return v.Uint64()
	case slog.KindFloat64:
		return v.Float64()
	case slog.KindDuration:
		return v.Duration().Milliseconds()
	case slog.KindTime:
		return v.Time().UTC().Format(time.RFC3339Nano)
	case slog.KindString:
		return v.String()
	default:
		return fmt.Sprint(v.Any())
	}
}
