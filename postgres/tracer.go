package postgres

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/jackc/pgx/v5"        // policy: allow — der Tracer hängt am Treiber von Postgres
	"github.com/jackc/pgx/v5/pgconn" // policy: allow — SQLSTATE des Fehlers statt seines Textes
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	semconv "go.opentelemetry.io/otel/semconv/v1.37.0"
	"go.opentelemetry.io/otel/trace"
)

// callTracer records the calls of pgx as client spans after the OpenTelemetry conventions for databases. It is not
// otelpgx: that one puts the message of an error into the span, in which PostgreSQL may name a value of the query, and
// records nothing for a call without a span in its context.
type callTracer struct {
	tracer   trace.Tracer
	database string
	attrs    []attribute.KeyValue
}

var (
	_ pgx.QueryTracer    = (*callTracer)(nil)
	_ pgx.BatchTracer    = (*callTracer)(nil)
	_ pgx.CopyFromTracer = (*callTracer)(nil)
	_ pgx.ConnectTracer  = (*callTracer)(nil)
)

func newCallTracer(cfg *pgx.ConnConfig) *callTracer {
	return &callTracer{
		tracer:   otel.Tracer("bausteine/postgres"),
		database: cfg.Database,
		attrs: []attribute.KeyValue{semconv.DBSystemNamePostgreSQL, semconv.DBNamespace(cfg.Database),
			semconv.ServerAddress(cfg.Host), semconv.ServerPort(int(cfg.Port))},
	}
}

// start starts the span of a call, named after the operation and the database ("SELECT auth").
func (t *callTracer) start(ctx context.Context, operation string) context.Context {
	ctx, _ = t.tracer.Start(ctx, operation+" "+t.database, trace.WithSpanKind(trace.SpanKindClient),
		trace.WithAttributes(t.attrs...), trace.WithAttributes(semconv.DBOperationName(operation)))
	return ctx
}

// markFailed marks the span of the call in ctx as failed, with the SQLSTATE or the type of the error instead of its
// message.
func markFailed(ctx context.Context, err error) {
	if err == nil {
		return
	}
	span := trace.SpanFromContext(ctx)
	kind := fmt.Sprintf("%T", err)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		kind = pgErr.Code
		span.SetAttributes(semconv.DBResponseStatusCode(pgErr.Code))
	}
	span.SetAttributes(semconv.ErrorTypeKey.String(kind))
	span.SetStatus(codes.Error, kind)
}

// end ends the span of the call in ctx.
func end(ctx context.Context, err error) {
	markFailed(ctx, err)
	trace.SpanFromContext(ctx).End()
}

// leadingKeyword is the first word of a statement.
var leadingKeyword = regexp.MustCompile(`^\s*([A-Za-z]+)`)

// operationOf is the operation of a statement (SELECT, INSERT, BEGIN …), QUERY if it does not start with a word.
func operationOf(sql string) string {
	if m := leadingKeyword.FindStringSubmatch(sql); m != nil {
		return strings.ToUpper(m[1])
	}
	return "QUERY"
}

// token is a part of a statement that has to be read as a whole: a string (E'…' with \' in it, '…'), a quoted identifier,
// a comment, a parameter ($1) or a number.
var token = regexp.MustCompile(`(?s)\b[eE]'(?:[^'\\]|''|\\.)*'|'(?:[^']|'')*'|"(?:[^"]|"")*"|--[^\n]*|/\*.*?\*/|\$?\b\d\w*(?:\.\d\w*)?\b`)

// textOf is the text of a statement without comments and with ? instead of its values. It is "" when a single quotation
// mark or dollar quoting is left over: the values in it are then not known for sure.
func textOf(sql string) string {
	text := token.ReplaceAllStringFunc(sql, func(part string) string {
		switch part[0] {
		case '"', '$':
			return part
		case '-', '/':
			return ""
		default:
			return "?"
		}
	})
	if strings.Contains(text, "'") || dollarQuote.MatchString(text) {
		return ""
	}
	return text
}

// dollarQuote is the start or end of a dollar-quoted string ($$ or $tag$).
var dollarQuote = regexp.MustCompile(`\$(?:[A-Za-z_]\w*)?\$`)

// TraceQueryStart starts the span of a Query, QueryRow or Exec.
func (t *callTracer) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	ctx = t.start(ctx, operationOf(data.SQL))
	if text := textOf(data.SQL); text != "" {
		trace.SpanFromContext(ctx).SetAttributes(semconv.DBQueryText(text))
	}
	return ctx
}

// TraceQueryEnd ends the span of a Query, QueryRow or Exec.
func (t *callTracer) TraceQueryEnd(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryEndData) {
	end(ctx, data.Err)
}

// TraceBatchStart starts the span of a batch: one call to the database, whatever the number of its statements.
func (t *callTracer) TraceBatchStart(ctx context.Context, _ *pgx.Conn, _ pgx.TraceBatchStartData) context.Context {
	return t.start(ctx, "BATCH")
}

// TraceBatchQuery marks the batch as failed when one of its statements failed.
func (t *callTracer) TraceBatchQuery(ctx context.Context, _ *pgx.Conn, data pgx.TraceBatchQueryData) {
	markFailed(ctx, data.Err)
}

// TraceBatchEnd ends the span of a batch.
func (t *callTracer) TraceBatchEnd(ctx context.Context, _ *pgx.Conn, data pgx.TraceBatchEndData) {
	end(ctx, data.Err)
}

// TraceCopyFromStart starts the span of a CopyFrom.
func (t *callTracer) TraceCopyFromStart(ctx context.Context, _ *pgx.Conn, _ pgx.TraceCopyFromStartData) context.Context {
	return t.start(ctx, "COPY")
}

// TraceCopyFromEnd ends the span of a CopyFrom.
func (t *callTracer) TraceCopyFromEnd(ctx context.Context, _ *pgx.Conn, data pgx.TraceCopyFromEndData) {
	end(ctx, data.Err)
}

// TraceConnectStart starts the span of a new connection: without it, a request that fails because the database is not
// reachable would show no call at all.
func (t *callTracer) TraceConnectStart(ctx context.Context, _ pgx.TraceConnectStartData) context.Context {
	return t.start(ctx, "CONNECT")
}

// TraceConnectEnd ends the span of a new connection.
func (t *callTracer) TraceConnectEnd(ctx context.Context, data pgx.TraceConnectEndData) {
	end(ctx, data.Err)
}
