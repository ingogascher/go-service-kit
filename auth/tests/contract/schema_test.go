package contract

import (
	"fmt"
	"testing"

	"github.com/ingogascher/go-service-kit/contracttest"

	"github.com/ingogascher/go-service-kit/auth/events"
)

// 012 TC-031 — the embedded event schema (S-040, S-041).
func TestTC012_031_EmbeddedEventSchema(t *testing.T) {
	cases := []struct {
		name      string
		role      string // JSON value of role
		wantValid bool
	}{
		{"user", `"user"`, true},
		{"editor", `"editor"`, true},
		{"Editor!", `"Editor!"`, false},
		{"42 (number)", `42`, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: schema, examples and counterexamples of auth.user_changed.v1 as the module embeds them; an event with
			// the role of the case
			schema := contracttest.LoadEventFS(t, events.Files, events.UserChanged)
			event := fmt.Sprintf(`{"user_id": "3f0c9a7e-1b2d-4e5f-8a9b-6c7d8e9f0a1b", "role": %s, "status": "active", "changed_at": "2026-12-13T10:00:00Z"}`, tc.role)

			// when: the event is checked against the embedded schema
			err := schema.Valid([]byte(event))

			// then
			if (err == nil) != tc.wantValid {
				t.Fatalf("valid %v (%v), want %v", err == nil, err, tc.wantValid)
			}
			examples, counterexamples := schema.Examples(t), schema.Counterexamples(t)
			if len(examples) == 0 || len(counterexamples) == 0 {
				t.Fatal("no examples or counterexamples embedded")
			}
			for name, body := range examples {
				if err := schema.Valid(body); err != nil {
					t.Fatalf("example %s invalid: %v", name, err)
				}
			}
			for reason, body := range counterexamples {
				if schema.Valid(body) == nil {
					t.Fatalf("counterexample %s valid", reason)
				}
			}
		})
	}
}
