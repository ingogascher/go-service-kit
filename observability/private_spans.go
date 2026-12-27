package observability

import (
	"context"
	"strings"

	"go.opentelemetry.io/otel/attribute"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
)

// personal are the attributes of a span that tell who asked, and for what.
var personal = map[attribute.Key]bool{
	"client.address": true, "client.port": true, "network.peer.address": true, "network.peer.port": true,
	"user_agent.original": true, "url.query": true,
}

// privateExporter leaves out of every span what tells something about a person; a trace follows a request, not a user.
type privateExporter struct{ sdktrace.SpanExporter }

func (e privateExporter) ExportSpans(ctx context.Context, spans []sdktrace.ReadOnlySpan) error {
	private := make([]sdktrace.ReadOnlySpan, 0, len(spans))
	for _, span := range spans {
		private = append(private, privateSpan{ReadOnlySpan: span, attributes: withoutPersonal(span.Attributes())})
	}
	return e.SpanExporter.ExportSpans(ctx, private)
}

type privateSpan struct {
	sdktrace.ReadOnlySpan
	attributes []attribute.KeyValue
}

func (s privateSpan) Attributes() []attribute.KeyValue { return s.attributes }

// withoutPersonal also cuts the parameters off the address of a called service.
func withoutPersonal(attributes []attribute.KeyValue) []attribute.KeyValue {
	kept := make([]attribute.KeyValue, 0, len(attributes))
	for _, a := range attributes {
		if personal[a.Key] {
			continue
		}
		if a.Key == "url.full" {
			address, _, _ := strings.Cut(a.Value.AsString(), "?")
			a = a.Key.String(address)
		}
		kept = append(kept, a)
	}
	return kept
}
