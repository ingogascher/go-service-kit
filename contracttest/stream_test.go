package contracttest_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ingogascher/go-service-kit/contracttest"
)

// streamContract is a contract with GET /x answering 200 as an event stream.
const streamContract = `openapi: 3.1.0
info: {title: x, version: "1"}
paths:
  /x:
    get:
      responses:
        "200":
          description: event stream
          content:
            text/event-stream:
              schema: {type: string}
`

// failures records what a check reports instead of failing the test.
type failures struct {
	testing.TB
	messages []string
}

func (f *failures) Helper() {}

func (f *failures) Errorf(format string, args ...any) {
	f.messages = append(f.messages, fmt.Sprintf(format, args...))
}

func (f *failures) Error(args ...any) { f.messages = append(f.messages, fmt.Sprint(args...)) }

// streamAPI loads the contract x from a contract repository in a directory of the test.
func streamAPI(t *testing.T) *contracttest.API {
	t.Helper()
	root := t.TempDir()
	for path, content := range map[string]string{
		"schemas/schemas/logs/log-entry.v1.schema.json": `{}`,
		"schemas/schemas/http/x.openapi.yaml":           streamContract,
	} {
		full := filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(full), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(root)
	return contracttest.LoadAPI(t, "x")
}

// 019 TC-012 — the contract test checks a response the contract describes as text/event-stream on status and content
// type; a different content type fails naming route and content type (S-021).
func TestTC019_012_ContractTestForEventStreams(t *testing.T) {
	cases := []struct {
		name        string
		status      int
		contentType string
		wantPass    bool
		wantNamed   []string
	}{
		{"200, text/event-stream", 200, "text/event-stream", true, nil},
		{"200, application/json", 200, "application/json", false, []string{"GET /x", "application/json"}},
		{"500, text/event-stream", 500, "text/event-stream", false, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: a contract with GET /x, answer 200 as text/event-stream
			api := streamAPI(t)
			check := &failures{TB: t}

			// when
			api.CheckEventStream(check, "GET /x", tc.status, tc.contentType)

			// then
			if tc.wantPass && len(check.messages) != 0 {
				t.Fatalf("failed with %v; want passed", check.messages)
			}
			if !tc.wantPass && len(check.messages) == 0 {
				t.Fatal("passed; want failed")
			}
			for _, word := range tc.wantNamed {
				if !strings.Contains(strings.Join(check.messages, "\n"), word) {
					t.Errorf("message %v does not name %q", check.messages, word)
				}
			}
		})
	}
}
