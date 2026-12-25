// Package support builds the gateway for tests with a fake auth service and a fake service in the same
// process (a route table like a project's, Routes). The fake auth service answers like the contract (checked by tests/contract) and counts what reaches it;
// the fake service keeps every request with its token.
package support

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ingogascher/go-service-kit/observability"
	"github.com/ingogascher/go-service-kit/tokencheck"
	"github.com/ingogascher/go-service-kit/tokencheck/tokentest"

	"github.com/ingogascher/go-service-kit/gateway"
)

// UpstreamService is the service behind the gateway in the tests (ServiceFake).
const UpstreamService = "service-a"

// Routes is the route table of the tests: the routes of the auth service as in its contract, and every method on the
// subtree of the service.
var Routes = []gateway.Route{
	{Method: http.MethodPost, Path: "/auth/login", Upstream: gateway.UpstreamAuth, Public: true},
	{Method: http.MethodPost, Path: "/auth/refresh", Upstream: gateway.UpstreamAuth, Public: true},
	{Method: http.MethodPost, Path: "/auth/logout", Upstream: gateway.UpstreamAuth, Public: true},
	{Method: http.MethodGet, Path: "/auth/me", Upstream: gateway.UpstreamAuth},
	{Method: http.MethodPost, Path: "/auth/password", Upstream: gateway.UpstreamAuth},
	{Method: http.MethodGet, Path: "/auth/users", Upstream: gateway.UpstreamAuth},
	{Method: http.MethodPost, Path: "/auth/users", Upstream: gateway.UpstreamAuth},
	{Method: http.MethodPost, Path: "/auth/users/{id}/role", Upstream: gateway.UpstreamAuth},
	{Method: http.MethodPost, Path: "/auth/users/{id}/deactivate", Upstream: gateway.UpstreamAuth},
	{Method: http.MethodPost, Path: "/auth/users/{id}/reactivate", Upstream: gateway.UpstreamAuth},
	{Method: http.MethodPost, Path: "/auth/users/{id}/password", Upstream: gateway.UpstreamAuth},
	{Method: http.MethodGet, Path: "/service-a/", Upstream: UpstreamService},
	{Method: http.MethodPost, Path: "/service-a/", Upstream: UpstreamService},
	{Method: http.MethodPut, Path: "/service-a/", Upstream: UpstreamService},
	{Method: http.MethodPatch, Path: "/service-a/", Upstream: UpstreamService},
	{Method: http.MethodDelete, Path: "/service-a/", Upstream: UpstreamService},
}

// ProjectURL is the default project address of the tests.
const ProjectURL = "http://localhost:8080"

// T2 is the token the fake auth service hands out when renewing: anna, issued one second after Now.
var (
	T2Claims = tokentest.Standard().IssuedAt(tokentest.Now.Add(time.Second))
	T2       = tokentest.Sign(tokentest.K1, T2Claims)
	T2Exp    = tokentest.Now.Add(time.Second + tokentest.TokenTTL)
)

// StandardToken is the standard token signed with K1.
var StandardToken = tokentest.Sign(tokentest.K1, tokentest.Standard())

// Recorded is a request that reached a fake.
type Recorded struct {
	Method string
	URI    string // the request target as sent (escaped path and query)
	Path   string
	Header http.Header
	Body   []byte
	Cookie string // value of the access token cookie, "" if none
}

type recorder struct {
	mu       sync.Mutex
	requests []Recorded
}

func (r *recorder) record(req *http.Request) Recorded {
	body, _ := io.ReadAll(req.Body)
	rec := Recorded{Method: req.Method, URI: req.RequestURI, Path: req.URL.Path, Header: req.Header.Clone(), Body: body}
	if c, err := req.Cookie(tokencheck.CookieName); err == nil {
		rec.Cookie = c.Value
	}
	r.mu.Lock()
	r.requests = append(r.requests, rec)
	r.mu.Unlock()
	return rec
}

// Requests returns what reached the fake since the last Reset.
func (r *recorder) Requests() []Recorded {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]Recorded(nil), r.requests...)
}

// Reset forgets the recorded requests.
func (r *recorder) Reset() { r.mu.Lock(); r.requests = nil; r.mu.Unlock() }

// AuthFake stands in for the auth service.
type AuthFake struct {
	recorder
	Server        *httptest.Server
	RefreshStatus int // status of /auth/refresh; 200 renews to RefreshToken
	// RefreshToken is the token a renewal hands out ("": T2).
	RefreshToken string
	// LoginAnswer, RefreshAnswer and LogoutAnswer replace the answer of their route (Status 0: as usual).
	LoginAnswer, RefreshAnswer, LogoutAnswer Answer
}

// Answer is an answer a fake gives instead of its usual one: status, headers and body (Status 0: the usual answer).
type Answer struct {
	Status int
	Header http.Header
	Body   any // nil: the identity of anna
}

// write writes the answer and tells whether it did (Status set).
func (a Answer) write(w http.ResponseWriter) bool {
	if a.Status == 0 {
		return false
	}
	for k, v := range a.Header {
		w.Header()[k] = v
	}
	body := a.Body
	if body == nil {
		body = userAnna
	}
	writeJSON(w, a.Status, body)
	return true
}

// Answers of the fake auth service, as the contract describes them.
var (
	userAnna     = map[string]string{"user_id": tokentest.Anna.ID, "name": "anna", "role": "user"}
	errorInvalid = map[string]string{"error": "invalid_token"}
)

// SignedIn is the body of a successful login or renewal of anna: her identity, the token and its remaining lifetime.
func SignedIn(token string) map[string]any {
	return map[string]any{"user_id": tokentest.Anna.ID, "name": "anna", "role": "user",
		"access_token": token, "expires_in": int(tokentest.TokenTTL.Seconds())}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// fakeCookies are the cookies of the fake: token 30 min, idle timeout 60 min, like the auth service.
var fakeCookies = tokencheck.Cookies{IdleTimeout: 60 * time.Minute}

func tokenCookie(w http.ResponseWriter, token string) {
	fakeCookies.Set(w, token, time.Now().Add(30*time.Minute))
}

// ServeHTTP answers like the auth service.
func (a *AuthFake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	a.record(r)
	switch r.Method + " " + r.URL.Path {
	case "GET /.well-known/jwks.json":
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(tokentest.JWKS(tokentest.K1))
	case "POST /auth/login":
		if a.LoginAnswer.write(w) {
			return
		}
		tokenCookie(w, StandardToken)
		writeJSON(w, http.StatusOK, userAnna)
	case "POST /auth/refresh":
		if a.RefreshAnswer.write(w) {
			return
		}
		if a.RefreshStatus != http.StatusOK {
			writeJSON(w, a.RefreshStatus, errorInvalid)
			return
		}
		token := T2
		if a.RefreshToken != "" {
			token = a.RefreshToken
		}
		tokenCookie(w, token)
		writeJSON(w, http.StatusOK, userAnna)
	case "POST /auth/logout":
		if a.LogoutAnswer.write(w) {
			return
		}
		fakeCookies.Clear(w)
		w.WriteHeader(http.StatusNoContent)
	default:
		writeJSON(w, http.StatusOK, userAnna)
	}
}

// ServiceFake stands in for a service behind the gateway.
type ServiceFake struct {
	recorder
	Server *httptest.Server
	// Answer replaces the answer 200 (Status 0: as usual).
	Answer Answer
}

// ServeHTTP keeps the request and answers 200, or Answer.
func (s *ServiceFake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.record(r)
	if s.Answer.write(w) {
		return
	}
	writeJSON(w, http.StatusOK, userAnna)
}

// Setup is a gateway with its fakes, clock and captured log.
type Setup struct {
	Auth    *AuthFake
	Service *ServiceFake
	Config  gateway.Config
	Gateway *gateway.Gateway
	Handler http.Handler
	Logs    *bytes.Buffer
	Clock   *tokentest.Clock
}

// Option changes the configuration or the start of the gateway.
type Option func(*options)

type options struct {
	configure []func(*gateway.Config)
	noKeys    bool
	routes    []gateway.Route
}

// WithRoutes builds the gateway with another route table (upstreams: the fakes).
func WithRoutes(routes ...gateway.Route) Option { return func(o *options) { o.routes = routes } }

// WithConfig changes the configuration.
func WithConfig(f func(*gateway.Config)) Option {
	return func(o *options) { o.configure = append(o.configure, f) }
}

// WithoutKeys starts the gateway without fetching the keys.
func WithoutKeys() Option { return func(o *options) { o.noKeys = true } }

func mustURL(t *testing.T, raw string) *url.URL {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

// NewGateway builds the gateway against fresh fakes; the keys (K1) are loaded and the fakes' records reset unless
// WithoutKeys is given.
func NewGateway(t *testing.T, opts ...Option) *Setup {
	t.Helper()
	var o options
	for _, opt := range opts {
		opt(&o)
	}
	s := &Setup{Auth: &AuthFake{RefreshStatus: http.StatusOK}, Service: &ServiceFake{}, Logs: &bytes.Buffer{}, Clock: tokentest.NewClock()}
	s.Auth.Server = httptest.NewServer(s.Auth)
	s.Service.Server = httptest.NewServer(s.Service)
	t.Cleanup(s.Auth.Server.Close)
	t.Cleanup(s.Service.Server.Close)
	s.Config = gateway.Config{
		ProjectURL: mustURL(t, ProjectURL),
		Upstreams: map[string]*url.URL{
			gateway.UpstreamAuth: mustURL(t, s.Auth.Server.URL),
			UpstreamService:      mustURL(t, s.Service.Server.URL),
		},
		Issuer:             tokentest.Issuer,
		IdleTimeout:        60 * time.Minute,
		MaxBodyBytes:       1 << 20,
		KeyRefreshInterval: 5 * time.Minute,
		Now:                s.Clock.Now,
	}
	for _, f := range o.configure {
		f(&s.Config)
	}
	logger := observability.NewLogger(s.Logs, observability.Service{Name: "gateway", Version: "test", Environment: "test"})
	routes := Routes
	if o.routes != nil {
		routes = o.routes
	}
	gw, err := gateway.New(s.Config, routes, logger)
	if err != nil {
		t.Fatalf("given: gateway not built: %v", err)
	}
	s.Gateway = gw
	if !o.noKeys {
		if err := s.Gateway.LoadKeys(t.Context()); err != nil {
			t.Fatalf("given: keys not loaded: %v", err)
		}
	}
	s.Handler = s.Gateway.Handler()
	s.Auth.Reset()
	s.Service.Reset()
	return s
}

// Do sends the request to the gateway.
func (s *Setup) Do(r *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	s.Handler.ServeHTTP(w, r)
	return w
}

// Request builds a request; a token goes into the cookie; state-changing requests carry the project address as
// origin unless the caller changes it.
func Request(method, path, token string, body io.Reader) *http.Request {
	r := httptest.NewRequestWithContext(context.Background(), method, path, body)
	if token != "" {
		AddCookie(r, token)
	}
	switch method {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		r.Header.Set("Origin", ProjectURL)
	}
	if body != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	return r
}

// AddCookie puts the token into the cookie of a request, like the browser.
func AddCookie(r *http.Request, token string) { tokencheck.AddCookie(r, token) }

// JSONBody is a request body with the JSON of v.
func JSONBody(v any) io.Reader {
	b, _ := json.Marshal(v)
	return strings.NewReader(string(b))
}

// TokenCookie returns the access token cookie a response sets, nil if none.
func TokenCookie(w *httptest.ResponseRecorder) *http.Cookie {
	for _, c := range w.Result().Cookies() {
		if c.Name == tokencheck.CookieName {
			return c
		}
	}
	return nil
}

// Logger is a logger after the log contract into the buffer.
func Logger(buf *bytes.Buffer) *slog.Logger {
	return observability.NewLogger(buf, observability.Service{Name: "gateway", Version: "test", Environment: "test"})
}
