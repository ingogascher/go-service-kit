package service_test

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/ingogascher/go-service-kit/jsonhttp"
	"github.com/ingogascher/go-service-kit/messaging/messagingtest"
	"github.com/ingogascher/go-service-kit/service"
	"github.com/ingogascher/go-service-kit/service/servicetest"
	"github.com/ingogascher/go-service-kit/tokencheck"
)

// keysMissing is the event of the log line of a start without keys.
const keysMissing = "service.keys_missing"

// outcome is what happened at a start from the environment: the error of the start (nil: it started), how long it
// took, its log lines and — if it started — the status of GET /healthz and of the request with the token.
type outcome struct {
	err    error
	took   time.Duration
	logs   *messagingtest.Logs
	health int
	status int
}

// startAndAsk starts the service from the environment with the role set (FromEnv, then LoadKeys) and, if it started,
// sends GET /healthz and GET path with the token ("" none) to its handler. A started service is closed when the test
// ends.
func startAndAsk(t *testing.T, env servicetest.Env, roles []tokencheck.Role, path, token string) outcome {
	t.Helper()
	out := outcome{logs: &messagingtest.Logs{}}
	begin := time.Now()
	setup, err := service.FromEnv(t.Context(), env.Getenv, out.logs, roles)
	if err != nil || setup == nil {
		out.took, out.err = time.Since(begin), err
		return out
	}
	t.Cleanup(setup.Close)
	setup.LoadKeys(t.Context())
	out.took = time.Since(begin)
	srv := serve(t, setup, roles)
	out.health = ask(t, srv, "/healthz", "")
	out.status = ask(t, srv, path, token)
	return out
}

// keysMissingLines counts the log lines service.keys_missing.
func (o outcome) keysMissingLines() int { return o.logs.Count(messagingtest.Event(keysMissing)) }

// routePath is the signed-in route of the role in the handler of the tests.
func routePath(role tokencheck.Role) string { return "/nur/" + string(role) }

// serve runs the handler of the service: health and a signed-in route per role of the set (nil: admin, user,
// guest) that answers 200. It stops when the test ends.
func serve(t *testing.T, setup *service.Setup, roles []tokencheck.Role) *httptest.Server {
	t.Helper()
	if len(roles) == 0 {
		roles = tokencheck.AllRoles
	}
	ok := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	table := make([]tokencheck.Route, 0, len(roles))
	for _, role := range roles {
		table = append(table, tokencheck.Route{Pattern: "GET " + routePath(role), Roles: []tokencheck.Role{role}, Handler: ok})
	}
	mux := jsonhttp.NewServeMux()
	if err := tokencheck.Register(mux, setup.Verifier, table); err != nil {
		t.Fatalf("given: route table: %v", err)
	}
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

// ask sends GET path with the token ("" none) and returns the status.
func ask(t *testing.T, srv *httptest.Server, path, token string) int {
	t.Helper()
	r, err := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	if token != "" {
		tokencheck.SetBearer(r, token)
	}
	resp, err := srv.Client().Do(r)
	if err != nil {
		t.Fatalf("GET %s: %v", path, err)
	}
	_ = resp.Body.Close()
	return resp.StatusCode
}
