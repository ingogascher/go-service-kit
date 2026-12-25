package postgres

import (
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/ingogascher/go-service-kit/messaging/messagingtest"
)

// 057 TC-011 — the entry of a call carries the text of the query, with placeholders instead of values (S-010).
func TestTC057_011_QueryTextWithoutValues(t *testing.T) {
	cases := []struct{ name, sql, want string }{
		{"parameter", "SELECT id FROM users WHERE name = $1", "SELECT id FROM users WHERE name = $1"},
		{"values in the text", "SELECT sha256 FROM t1 WHERE name = 'o''brien' AND age > 42 AND rate < 1.5 LIMIT 10",
			"SELECT sha256 FROM t1 WHERE name = ? AND age > ? AND rate < ? LIMIT ?"},
		{"open quotation mark", `SELECT E'it\'s geheim'`, ""},
		{"dollar quoting", "SELECT $$geheim$$", ""},
		{"dollar quoting with a tag", "SELECT $a$geheim$a$", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given
			spans, _ := messagingtest.RecordSpans(t)
			tracer := newCallTracer(&pgx.ConnConfig{})

			// when
			ctx := tracer.TraceQueryStart(t.Context(), nil, pgx.TraceQueryStartData{SQL: tc.sql})
			tracer.TraceQueryEnd(ctx, nil, pgx.TraceQueryEndData{})

			// then
			if got := messagingtest.SpanAttribute(spans.Ended()[0], "db.query.text"); got != tc.want {
				t.Errorf("text %q, want %q", got, tc.want)
			}
		})
	}
}
