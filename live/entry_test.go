package live_test

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ingogascher/go-service-kit/jsonhttp"
	"github.com/ingogascher/go-service-kit/live"
	"github.com/ingogascher/go-service-kit/messaging/messagingtest"
	"github.com/ingogascher/go-service-kit/service/servicetest"
	"github.com/ingogascher/go-service-kit/tokencheck"
)

// entryVariable makes the test binary the program of TC-007: it only calls the entry of the live service.
const entryVariable = "LIVE_TEST_ENTRY"

// channelRoutes is the route table of the program: the live channel for every role.
func channelRoutes(hub http.Handler) []tokencheck.Route {
	return []tokencheck.Route{{Pattern: "GET /live/events", Roles: tokencheck.AllRoles, Handler: hub}}
}

func TestMain(m *testing.M) {
	if os.Getenv(entryVariable) == "1" {
		live.Main(live.Project{Routes: channelRoutes})
		os.Exit(0) // a clean stop returns from Main; the program must not run the tests
	}
	os.Exit(m.Run())
}

// startWait bounds a start of the live service in the tests.
const startWait = 15 * time.Second

// 023 TC-006 (rows 2–4) — the entry of the live service does not start with a live event without a role or with a
// route table the module rejects; the error names the event or the route and its role. A refused start does not ask
// the auth service for its keys: no log line service.keys_missing (S-006, S-014).
func TestTC023_006_EntryRefusesTheStart(t *testing.T) {
	cases := []struct {
		name         string
		events       string
		routes       func(hub http.Handler) []tokencheck.Route
		refusingAuth bool // AUTH_SERVICE_URL refuses the connection; else the stand-in auth service
		named        []string
	}{
		{"live event without a role", "a.b.v1=", channelRoutes, false, []string{"a.b.v1"}},
		{"route for the role editor", "a.b.v1=admin", func(hub http.Handler) []tokencheck.Route {
			return []tokencheck.Route{{Pattern: "GET /live/editor", Roles: []tokencheck.Role{"editor"}, Handler: hub}}
		}, false, []string{"GET /live/editor", "editor"}},
		{"live event without a role, auth service refuses", "a.b.v1=", channelRoutes, true, []string{"a.b.v1"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: a project service with the role set admin, user, guest and the route table of the case; a valid
			// environment with the auth service of the case, the live events of the case, a broker address nobody
			// listens on
			p := live.Project{Roles: tokencheck.AllRoles, Routes: tc.routes}
			authURL := servicetest.Refusing
			if !tc.refusingAuth {
				authURL = servicetest.AuthService(t).URL
			}
			env := servicetest.Standard(authURL).
				With(live.EventsVariable, tc.events).With("LISTEN_ADDRESS", servicetest.FreeAddress(t))
			logs := &messagingtest.Logs{}
			ctx, cancel := context.WithTimeout(t.Context(), startWait)
			defer cancel()

			// when
			err := live.Run(ctx, env.Getenv, logs, p)

			// then
			if err == nil {
				t.Fatal("started; want no start")
			}
			for _, word := range tc.named {
				if !strings.Contains(err.Error(), word) {
					t.Errorf("error %q does not name %s", err, word)
				}
			}
			if tc.refusingAuth {
				if n := logs.Count(messagingtest.Event("service.keys_missing")); n != 0 {
					t.Errorf("%d log lines service.keys_missing, want none:\n%s", n, logs.String())
				}
			}
		})
	}
}

// proxy is a stand-in HTTP proxy that records the addresses asked through it and answers 502.
type proxy struct {
	mu    sync.Mutex
	asked []string
	srv   *httptest.Server
}

func newProxy(t *testing.T) *proxy {
	t.Helper()
	p := &proxy{}
	p.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p.mu.Lock()
		p.asked = append(p.asked, r.RequestURI)
		p.mu.Unlock()
		w.WriteHeader(http.StatusBadGateway)
	}))
	t.Cleanup(p.srv.Close)
	return p
}

// wasAsked tells whether the address went through the proxy.
func (p *proxy) wasAsked(address string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, a := range p.asked {
		if a == address {
			return true
		}
	}
	return false
}

// healthService answers GET /healthz with 200 at the address until the test ends.
func healthService(t *testing.T, address string) {
	t.Helper()
	var lc net.ListenConfig
	l, err := lc.Listen(t.Context(), "tcp", address)
	if err != nil {
		t.Fatalf("given: listen %s: %v", address, err)
	}
	srv := &http.Server{Handler: jsonhttp.NewServeMux(), ReadHeaderTimeout: time.Second}
	go func() { _ = srv.Serve(l) }()
	t.Cleanup(func() { _ = srv.Close() })
}

// program is the test binary running as the program of TC-007.
type program struct {
	cmd    *exec.Cmd
	output *messagingtest.Logs
	done   chan struct{}
	err    error
}

// runProgram starts the program with the command (none: no argument) in the environment; it is stopped when the test
// ends.
func runProgram(t *testing.T, env servicetest.Env, args ...string) *program {
	t.Helper()
	p := &program{output: &messagingtest.Logs{}, done: make(chan struct{})}
	p.cmd = exec.CommandContext(context.WithoutCancel(t.Context()), os.Args[0], args...) //nolint:gosec // G204: the test binary itself
	p.cmd.Env = env.With(entryVariable, "1").List()
	p.cmd.Stdout, p.cmd.Stderr = p.output, p.output
	if err := p.cmd.Start(); err != nil {
		t.Fatalf("start the program: %v", err)
	}
	go func() { p.err = p.cmd.Wait(); close(p.done) }()
	t.Cleanup(func() {
		_ = p.cmd.Process.Signal(os.Interrupt)
		select {
		case <-p.done:
		case <-time.After(startWait):
			_ = p.cmd.Process.Kill()
			<-p.done
		}
	})
	return p
}

// exitCode waits for the end of the program; -1 if it did not end within the wait.
func (p *program) exitCode(wait time.Duration) int {
	select {
	case <-p.done:
	case <-time.After(wait):
		return -1
	}
	var exit *exec.ExitError
	if errors.As(p.err, &exit) {
		return exit.ExitCode()
	}
	if p.err != nil {
		return -1
	}
	return 0
}

// 023 TC-007 — the commands of the entry: none and any other start the service like serve, the default address of
// the auth service is http://auth-service:8080; healthcheck tells by its exit code whether the service at
// LISTEN_ADDRESS answers (S-007, S-002).
func TestTC023_007_CommandsOfTheEntry(t *testing.T) { //nolint:gocyclo // one table of cases, each with its own check
	const defaultKeys = "http://auth-service:8080/.well-known/jwks.json"
	cases := []struct {
		name        string
		args        []string
		auth        string // "proxy": AUTH_SERVICE_URL unset, HTTP_PROXY records; "stand-in": the stand-in auth service
		listening   bool   // a service answers at LISTEN_ADDRESS before the program runs
		wantHealthy bool
		wantExit    string // "0", "not 0" or "": runs on
		wantAsked   string
	}{
		{"no command, AUTH_SERVICE_URL unset", nil, "proxy", false, true, "", defaultKeys},
		{"foo", []string{"foo"}, "stand-in", false, true, "", ""},
		{"healthcheck without a service", []string{"healthcheck"}, "", false, false, "not 0", ""},
		{"healthcheck with a service", []string{"healthcheck"}, "", true, false, "0", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: a valid environment without live events, a broker address nobody listens on, the auth service of
			// the case
			address := servicetest.FreeAddress(t)
			env := servicetest.Standard("").With("LISTEN_ADDRESS", address)
			var recorder *proxy
			switch tc.auth {
			case "proxy":
				recorder = newProxy(t)
				env = env.With("HTTP_PROXY", recorder.srv.URL)
			case "stand-in":
				env = env.With("AUTH_SERVICE_URL", servicetest.AuthService(t).URL)
			}
			if tc.listening {
				healthService(t, address)
			}

			// when
			prog := runProgram(t, env, tc.args...)

			// then
			if tc.wantHealthy && !servicetest.Healthy(address, startWait) {
				t.Errorf("health at %s not 200; output:\n%s", address, prog.output.String())
			}
			if tc.wantAsked != "" && !recorder.wasAsked(tc.wantAsked) {
				t.Errorf("%s not asked through the proxy; output:\n%s", tc.wantAsked, prog.output.String())
			}
			switch tc.wantExit {
			case "0":
				if code := prog.exitCode(startWait); code != 0 {
					t.Errorf("exit code %d, want 0; output:\n%s", code, prog.output.String())
				}
			case "not 0":
				if code := prog.exitCode(startWait); code == 0 || code == -1 {
					t.Errorf("exit code %d, want an end with a code other than 0; output:\n%s", code, prog.output.String())
				}
			}
		})
	}
}
