package integration

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"

	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"

	"github.com/ingogascher/go-service-kit/auth"
	"github.com/ingogascher/go-service-kit/auth/tests/support"
	"github.com/ingogascher/go-service-kit/database/databasetest"
	"github.com/ingogascher/go-service-kit/messaging/messagingtest"
	"github.com/ingogascher/go-service-kit/tokencheck/tokentest"
)

// 057 TC-004 — the database calls of a request stand in its trace with duration and address of the database, a failed
// one marked as error, none with a value of the query (S-009, S-010).
func TestTC057_004_DatabaseCallsInTheTrace(t *testing.T) {
	databasetest.OnlyPostgres(t, "die Einträge entstehen im Treiber von Postgres")
	database, err := url.Parse(os.Getenv("TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	const tenant = "mandant-geheim"
	cases := []struct {
		name   string
		opts   []support.Option
		act    func(a *support.App, admin string) *httptest.ResponseRecorder
		status int
		failed int      // calls marked as error
		values []string // values of the queries, none may stand in the trace
	}{
		{"login", nil, func(a *support.App, _ string) *httptest.ResponseRecorder {
			return a.Login("anna", tokentest.Anna.Secret, "")
		}, http.StatusOK, 0, []string{"anna", tokentest.Anna.ID}},
		{"failed call, Postgres names the value in the detail", nil, func(a *support.App, admin string) *httptest.ResponseRecorder {
			return a.Do(http.MethodPost, "/auth/users", map[string]string{"name": "Anna", "role": "user", "password": "anna-zwei-geheim-2026"}, admin, "")
		}, http.StatusConflict, 1, []string{"anna", "argon2id"}},
		{"failed call, Postgres names the value in the message", []support.Option{support.WithOptions(func(o *auth.Options) {
			o.Claims = auth.Claims{Names: []string{"tenant"}, Values: func(ctx context.Context, db auth.DB, _ string) (map[string]any, error) {
				var id string
				return nil, db.WithContext(ctx).Raw("SELECT CAST(CAST(? AS text) AS uuid)", tenant).Scan(&id).Error // policy: allow — Postgres nennt den Wert nur in dieser Meldung
			}}
		})}, func(a *support.App, _ string) *httptest.ResponseRecorder {
			return a.Login("anna", tokentest.Anna.Secret, "")
		}, http.StatusServiceUnavailable, 1, []string{"anna", tokentest.Anna.ID, tenant}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: the auth service at the disposable database, traces are recorded
			spans, _ := messagingtest.RecordSpans(t)
			a := support.Start(t, tc.opts...)
			admin := adminToken(t, a)

			// when
			w := tc.act(a, admin)

			// then
			if w.Code != tc.status {
				t.Fatalf("status %d, want %d: %s", w.Code, tc.status, w.Body.String())
			}
			calls := databaseCalls(requestTrace(t, spans))
			if len(calls) == 0 {
				t.Fatal("no database call in the trace of the request")
			}
			failed := 0
			for _, call := range calls {
				if !call.EndTime().After(call.StartTime()) {
					t.Errorf("%s: no duration", call.Name())
				}
				if got := messagingtest.SpanAttribute(call, "server.address"); got != database.Hostname() {
					t.Errorf("%s: address %q, want %q", call.Name(), got, database.Hostname())
				}
				if call.Status().Code == codes.Error {
					failed++
				}
				content := strings.ToLower(fmt.Sprint(call.Name(), call.Attributes(), call.Events(), call.Status()))
				for _, value := range tc.values {
					if strings.Contains(content, strings.ToLower(value)) {
						t.Errorf("entry contains the value %q: %s", value, content)
					}
				}
			}
			if failed != tc.failed {
				t.Errorf("%d calls marked as error, want %d", failed, tc.failed)
			}
		})
	}
}

// requestTrace are the ended spans in the trace of the one request to the service.
func requestTrace(t *testing.T, spans *tracetest.SpanRecorder) []sdktrace.ReadOnlySpan {
	t.Helper()
	var request trace.TraceID
	for _, s := range spans.Ended() {
		if s.SpanKind() == trace.SpanKindServer {
			request = s.SpanContext().TraceID()
		}
	}
	if !request.IsValid() {
		t.Fatal("the request has no trace")
	}
	var out []sdktrace.ReadOnlySpan
	for _, s := range spans.Ended() {
		if s.SpanContext().TraceID() == request {
			out = append(out, s)
		}
	}
	return out
}

// databaseCalls are the spans of calls to a PostgreSQL database.
func databaseCalls(spans []sdktrace.ReadOnlySpan) []sdktrace.ReadOnlySpan {
	var out []sdktrace.ReadOnlySpan
	for _, s := range spans {
		if messagingtest.SpanAttribute(s, "db.system.name") == "postgresql" {
			out = append(out, s)
		}
	}
	return out
}
