// Package servicetest is the test support of the start from the environment (package service): the standard
// environment of a service, a stand-in auth service that serves the keys of tokentest, and tokens of the standard
// users issued now (the service checks them on the system clock). Test support only: production code never imports
// it.
package servicetest

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/ingogascher/go-service-kit/messaging/messagingtest"
	"github.com/ingogascher/go-service-kit/tokencheck"
	"github.com/ingogascher/go-service-kit/tokencheck/tokentest"
)

// NoBroker is a broker address nobody listens on: the connection to RabbitMQ never comes, the start does not wait for
// it.
const NoBroker = "amqp://127.0.0.1:1/"

// Refusing is an address of an auth service that refuses the connection.
const Refusing = "http://127.0.0.1:1"

// ServiceName is the name of the service in the standard environment.
const ServiceName = "testdienst"

// Env is an environment of a service: variable → value; a missing variable is unset.
type Env map[string]string

// Standard is the standard environment of a service: its name and environment, no trace export, RabbitMQ at NoBroker
// with a short retry interval, the auth service at authURL ("" unset).
func Standard(authURL string) Env {
	env := Env{
		"OTEL_SERVICE_NAME":        ServiceName,
		"OTEL_RESOURCE_ATTRIBUTES": "service.version=test,deployment.environment.name=test",
		"OTEL_TRACES_EXPORTER":     "none",
		"RABBITMQ_URL":             NoBroker,
		"RABBITMQ_USER":            ServiceName,
		"RABBITMQ_PASSWORD":        messagingtest.Password(ServiceName),
		"RABBITMQ_RETRY_INTERVAL":  "200ms",
	}
	if authURL != "" {
		env["AUTH_SERVICE_URL"] = authURL
	}
	return env
}

// With is a copy with the variable set.
func (e Env) With(name, value string) Env {
	out := make(Env, len(e)+1)
	for k, v := range e {
		out[k] = v
	}
	out[name] = value
	return out
}

// Without is a copy without the variable.
func (e Env) Without(name string) Env {
	out := e.With(name, "")
	delete(out, name)
	return out
}

// Getenv reads the environment like os.Getenv.
func (e Env) Getenv(name string) string { return e[name] }

// List is the environment as a process gets it: "NAME=value" per variable.
func (e Env) List() []string {
	out := make([]string, 0, len(e))
	for k, v := range e {
		out = append(out, k+"="+v)
	}
	return out
}

// AuthService is a stand-in auth service that serves the public key K1 of tokentest at /.well-known/jwks.json; it
// stops when the test ends.
func AuthService(t testing.TB) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/jwks.json", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(tokentest.JWKS(tokentest.K1))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

// SilentAuthService is an auth service that takes the connection and never answers (until the test ends).
func SilentAuthService(t testing.TB) *httptest.Server {
	t.Helper()
	gone := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-gone:
		}
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(func() { close(gone) })
	return srv
}

// Token is a token of the standard user of the role (another role: anna with that role), signed with K1 by the
// issuer, issued now and valid for 30 minutes.
func Token(role tokencheck.Role, issuer string) string {
	u, session := tokentest.Anna, tokentest.AnnaSession
	switch role {
	case tokencheck.RoleAdmin:
		u, session = tokentest.Admin, tokentest.AdminSession
	case tokencheck.RoleGuest:
		u, session = tokentest.Gast, tokentest.GastSession
	}
	claims := tokentest.For(u, session).IssuedAt(time.Now()).With("role", string(role)).With("iss", issuer)
	return tokentest.Sign(tokentest.K1, claims)
}

// FreeAddress is an address on 127.0.0.1 with a port nobody listens on right now (LISTEN_ADDRESS of a service).
func FreeAddress(t testing.TB) string {
	t.Helper()
	var lc net.ListenConfig
	l, err := lc.Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("given: no free port: %v", err)
	}
	address := l.Addr().String()
	_ = l.Close()
	return address
}

// Healthy polls GET /healthz at the address until it answers 200 or the timeout passes; it tells whether it did.
func Healthy(address string, timeout time.Duration) bool {
	client := &http.Client{Timeout: 500 * time.Millisecond}
	return messagingtest.Eventually(timeout, func() bool { return healthz(client, address) == http.StatusOK })
}

// healthz asks GET /healthz at the address once; 0 if no answer came.
func healthz(client *http.Client, address string) int {
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, "http://"+address+"/healthz", nil)
	if err != nil {
		return 0
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0
	}
	_ = resp.Body.Close()
	return resp.StatusCode
}
