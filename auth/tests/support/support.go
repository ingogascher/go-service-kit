// Package support starts the auth service for integration tests against the disposable database of the dev
// container (TEST_DATABASE_URL): a fresh, migrated schema per test, the standard users with their known passwords,
// sessions, tokens relative to the real clock, and requests from a chosen client address.
package support

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ingogascher/go-service-kit/observability"
	"github.com/ingogascher/go-service-kit/tokencheck"
	"github.com/ingogascher/go-service-kit/tokencheck/tokentest"

	"github.com/ingogascher/go-service-kit/auth"
	"github.com/ingogascher/go-service-kit/auth/internal/shared/db"
	"github.com/ingogascher/go-service-kit/auth/internal/shared/passwords"
)

// DefaultClient is the client address of a request unless the test names another.
const DefaultClient = "192.0.2.10"

// BaseEnv is the environment of the service in the tests (database added by Start).
func BaseEnv() map[string]string {
	return map[string]string{
		"PROJECT_URL":              "http://localhost:8080",
		"AUTH_SIGNING_KEY":         tokentest.K1.PKCS8Base64(),
		"AUTH_SIGNING_KEY_ID":      tokentest.K1.ID,
		"AUTH_TOKEN_ISSUER":        tokentest.Issuer,
		"AUTH_IDLE_TIMEOUT":        "60m",
		"AUTH_TOKEN_TTL":           "30m",
		"AUTH_SESSION_MAX_AGE":     "168h",
		"OTEL_SERVICE_NAME":        "auth-service",
		"OTEL_TRACES_EXPORTER":     "none",
		"OTEL_RESOURCE_ATTRIBUTES": "service.version=test,deployment.environment.name=test",
		// A broker nobody listens at: events stay stored in the outbox (tests of 008 set a real one).
		"RABBITMQ_URL":      "amqp://127.0.0.1:1/",
		"RABBITMQ_USER":     "auth-service",
		"RABBITMQ_PASSWORD": "auth-service-test",
	}
}

// databaseURL is the disposable database of the dev container.
func databaseURL(t *testing.T) string {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Fatal("TEST_DATABASE_URL is not set (integration tests run in the dev container: make test-functional)")
	}
	return url
}

// ResetDatabase drops everything and migrates a fresh schema.
func ResetDatabase(t *testing.T) *pgxpool.Pool {
	t.Helper()
	ctx := context.Background()
	pool, err := db.Open(ctx, databaseURL(t))
	if err != nil {
		t.Fatalf("given: %v", err)
	}
	t.Cleanup(pool.Close)
	if _, err := pool.Exec(ctx, "DROP SCHEMA public CASCADE; CREATE SCHEMA public"); err != nil {
		t.Fatalf("given: reset: %v", err)
	}
	if err := db.Migrate(ctx, pool); err != nil {
		t.Fatalf("given: migrate: %v", err)
	}
	return pool
}

var (
	hashesOnce sync.Once
	hashes     map[string]string
)

// standardHashes hashes the passwords of the standard users once per test run, with the service's parameters.
func standardHashes(t *testing.T) map[string]string {
	t.Helper()
	hashesOnce.Do(func() {
		h := passwords.NewArgon2id()
		hashes = map[string]string{}
		for _, u := range tokentest.StandardUsers {
			encoded, err := h.Hash(u.Secret)
			if err != nil {
				panic(err)
			}
			hashes[u.ID] = encoded
		}
	})
	return hashes
}

// SeedStandardUsers inserts admin, anna, gast and bernd (deactivated).
func SeedStandardUsers(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	SeedUsers(t, pool, tokentest.StandardUsers)
}

// StandardUsersOf are the standard users whose role is in the role set (a start with another role set than the
// default leaves out the others, e.g. gast without guest).
func StandardUsersOf(roles []tokencheck.Role) []tokentest.User {
	var out []tokentest.User
	for _, u := range tokentest.StandardUsers {
		if slices.Contains(roles, tokencheck.Role(u.Role)) {
			out = append(out, u)
		}
	}
	return out
}

// SeedUsers inserts the users.
func SeedUsers(t *testing.T, pool *pgxpool.Pool, us []tokentest.User) {
	t.Helper()
	for _, u := range us {
		if _, err := pool.Exec(context.Background(),
			"INSERT INTO users (id, name, role, active, password_hash) VALUES ($1, $2, $3, $4, $5)",
			u.ID, u.Name, u.Role, u.Active, standardHashes(t)[u.ID]); err != nil {
			t.Fatalf("given: user %s: %v", u.Name, err)
		}
	}
}

// OpenSession inserts an open session of the user, created at the given time.
func OpenSession(t *testing.T, pool *pgxpool.Pool, userID, sessionID string, createdAt time.Time) {
	t.Helper()
	if _, err := pool.Exec(context.Background(),
		"INSERT INTO sessions (id, user_id, created_at) VALUES ($1, $2, $3)", sessionID, userID, createdAt); err != nil {
		t.Fatalf("given: session: %v", err)
	}
}

// Token is a token of the user in the session, signed with K1, issued now (real clock) shifted by `issued`.
func Token(u tokentest.User, sessionID string, issued time.Duration) string {
	return tokentest.Sign(tokentest.K1, tokentest.For(u, sessionID).IssuedAt(time.Now().Add(issued)))
}

// StandardToken is anna's token of her open session, issued now.
func StandardToken() string { return Token(tokentest.Anna, tokentest.AnnaSession, 0) }

// App is the started service with its database and captured log.
type App struct {
	*auth.App
	Handler http.Handler
	Pool    *pgxpool.Pool
	Logs    *bytes.Buffer
	Env     map[string]string
}

// Option changes how Start builds the service.
type Option func(*startOptions)

type startOptions struct {
	env     map[string]string
	unset   []string
	noUsers bool
	keepDB  *pgxpool.Pool
	appOpts auth.Options
}

// WithEnv sets a variable of the environment.
func WithEnv(key, value string) Option {
	return func(o *startOptions) { o.env[key] = value }
}

// WithoutEnv removes a variable from the environment.
func WithoutEnv(key string) Option {
	return func(o *startOptions) { o.unset = append(o.unset, key) }
}

// WithoutUsers starts on a database without users.
func WithoutUsers() Option { return func(o *startOptions) { o.noUsers = true } }

// OnDatabase starts on the existing database (a restart) instead of a fresh one.
func OnDatabase(pool *pgxpool.Pool) Option { return func(o *startOptions) { o.keepDB = pool } }

// WithOptions changes the extension points the service is built with (e.g. parts of TestProject).
func WithOptions(f func(*auth.Options)) Option { return func(o *startOptions) { f(&o.appOpts) } }

// WithHasher builds the service with another password hasher.
func WithHasher(h passwords.Hasher) Option { return func(o *startOptions) { o.appOpts.Hasher = h } }

// Prepare builds the database and environment like Start, but leaves the start to the test (auth.New).
func Prepare(t *testing.T, opts ...Option) (map[string]string, *pgxpool.Pool, auth.Options) {
	t.Helper()
	o := startOptions{env: BaseEnv()}
	for _, opt := range opts {
		opt(&o)
	}
	pool := o.keepDB
	if pool == nil {
		pool = ResetDatabase(t)
		if o.appOpts.Migrations != nil {
			MigrateProject(t, pool, o.appOpts.Migrations)
		}
		if !o.noUsers {
			SeedUsers(t, pool, StandardUsersOf(o.appOpts.RoleSet()))
			OpenSession(t, pool, tokentest.Anna.ID, tokentest.AnnaSession, time.Now().Add(-time.Hour))
		}
	}
	o.env["DATABASE_URL"] = databaseURL(t)
	for _, k := range o.unset {
		delete(o.env, k)
	}
	return o.env, pool, o.appOpts
}

// Start prepares the database (standard users, anna's open session) and starts the service.
func Start(t *testing.T, opts ...Option) *App {
	t.Helper()
	env, pool, appOpts := Prepare(t, opts...)
	logs := &bytes.Buffer{}
	logger := observability.NewLogger(&syncWriter{w: logs}, observability.Service{Name: "auth-service", Version: "test", Environment: "test"})
	a, err := auth.New(context.Background(), func(k string) string { return env[k] }, logger, appOpts)
	if err != nil {
		t.Fatalf("given: service does not start: %v", err)
	}
	t.Cleanup(a.Close)
	return &App{App: a, Handler: a.Handler(), Pool: pool, Logs: logs, Env: env}
}

type syncWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (s *syncWriter) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.w.Write(p)
}

// Do sends a request: body as JSON (nil: none), token as bearer token ("" none), from the client address.
func (a *App) Do(method, path string, body any, token, from string) *httptest.ResponseRecorder {
	var reader io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		reader = bytes.NewReader(b)
	}
	r := httptest.NewRequest(method, path, reader)
	if body != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		tokencheck.SetBearer(r, token)
	}
	if from == "" {
		from = DefaultClient
	}
	r.RemoteAddr = from + ":50000"
	w := httptest.NewRecorder()
	a.Handler.ServeHTTP(w, r)
	return w
}

// Login signs in with name and password from the client address ("" default).
func (a *App) Login(name, secret, from string) *httptest.ResponseRecorder {
	return a.Do(http.MethodPost, "/auth/login", map[string]string{"name": name, "password": secret}, "", from)
}

// Refresh renews with the token.
func (a *App) Refresh(token string) *httptest.ResponseRecorder {
	return a.Do(http.MethodPost, "/auth/refresh", nil, token, "")
}

// TokenCookie is the access token cookie of a response, nil if none.
func TokenCookie(w *httptest.ResponseRecorder) *http.Cookie {
	for _, c := range w.Result().Cookies() {
		if c.Name == tokencheck.CookieName {
			return c
		}
	}
	return nil
}

// IssuedToken is the token a login or renewal answers with, "" if none.
func IssuedToken(w *httptest.ResponseRecorder) string {
	var body struct {
		AccessToken string `json:"access_token"`
	}
	if json.Unmarshal(w.Body.Bytes(), &body) == nil && body.AccessToken != "" {
		return body.AccessToken
	}
	if c := TokenCookie(w); c != nil {
		return c.Value
	}
	return ""
}

// Body decodes a JSON body into a map.
func Body(t *testing.T, w *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("body %q: %v", w.Body.String(), err)
	}
	return out
}

// Claims decodes the payload of a token (no verification).
func Claims(t *testing.T, token string) map[string]any {
	t.Helper()
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		t.Fatalf("not a token: %q", token)
	}
	return decodeSegment(t, parts[1])
}

// Header decodes the header of a token.
func Header(t *testing.T, token string) map[string]any {
	t.Helper()
	return decodeSegment(t, strings.Split(token, ".")[0])
}

// StoredEvent is an event the service stored in its outbox to publish (messaging.OutboxTable).
type StoredEvent struct {
	Position          int64
	Name, Body, Trace string
}

// StoredEvents are the events in the outbox of the service, in the order of their position.
func (a *App) StoredEvents(t *testing.T) []StoredEvent {
	t.Helper()
	rows, err := a.Pool.Query(context.Background(),
		"SELECT position, name, body::text, trace::text FROM event_outbox ORDER BY position")
	if err != nil {
		t.Fatalf("reading the stored events: %v", err)
	}
	events, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (StoredEvent, error) {
		var e StoredEvent
		err := r.Scan(&e.Position, &e.Name, &e.Body, &e.Trace)
		return e, err
	})
	if err != nil {
		t.Fatalf("reading the stored events: %v", err)
	}
	return events
}
