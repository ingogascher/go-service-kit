package contracttest

import (
	"fmt"
	"mime"
	"sort"
	"strings"
	"testing"
)

// CheckEventStream checks a response of the route ("METHOD /path/{param}") that the contract describes as an event
// stream (text/event-stream): the status must be listed and the content type must be one of the contract for it; the
// error names route and content type. The messages of the stream are not checked: the events in them are checked by
// the contract tests of their consumers.
func (a *API) CheckEventStream(t testing.TB, route string, status int, contentType string) {
	t.Helper()
	what := fmt.Sprintf("response %d of %s", status, route)
	response, _, ok := a.contractResponse(t, route, status, what)
	if !ok {
		return
	}
	content, _ := response["content"].(map[string]any)
	mediaType, _, err := mime.ParseMediaType(contentType)
	if _, listed := content[mediaType]; err != nil || !listed {
		t.Errorf("%s: content type %q, the contract has %s", what, contentType, strings.Join(sortedKeys(content), ", "))
	}
}

// sortedKeys are the keys of m, sorted ("none" for none).
func sortedKeys(m map[string]any) []string {
	if len(m) == 0 {
		return []string{"none"}
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
