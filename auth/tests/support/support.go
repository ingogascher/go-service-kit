// Package support starts the auth service for tests with a database, SQLite or PostgreSQL (package databasetest): a
// fresh, migrated schema per test, the standard users with their known passwords,
// sessions, tokens relative to the real clock, and requests from a chosen client address.
package support

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/ingogascher/go-service-kit/database/databasetest"
	"github.com/ingogascher/go-service-kit/messaging"
	"github.com/ingogascher/go-service-kit/observability"
	"github.com/ingogascher/go-service-kit/tokencheck"
	"github.com/ingogascher/go-service-kit/tokencheck/tokentest"

	"github.com/ingogascher/go-service-kit/auth"
	"github.com/ingogascher/go-service-kit/auth/internal/shared/passwords"
	"github.com/ingogascher/go-service-kit/auth/internal/shared/users"
)

// DefaultClient is the client address of a request unless the test names another.
const DefaultClient = "192.0.2.10"

// BaseEnv is the environment of the service in the tests (database added by Start).
func BaseEnv() map[string]string {
	return map[string]string{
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

// Database is the database of a test with its URL, for the environment of the service.
type Database struct {
	*gorm.DB
	URL string
}

// ResetDatabase is a fresh database with the tables of the module: a SQLite file, or with TEST_DATABASE_URL the
// disposable PostgreSQL database.
func ResetDatabase(t *testing.T) *Database {
	t.Helper()
	url := databasetest.URL(t)
	db := &Database{DB: databasetest.Empty(t, url), URL: url}
	MigrateProject(t, db, nil)
	return db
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
func SeedStandardUsers(t *testing.T, db *Database) {
	t.Helper()
	SeedUsers(t, db, tokentest.StandardUsers)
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
func SeedUsers(t *testing.T, db *Database, us []tokentest.User) {
	t.Helper()
	for _, u := range us {
		InsertUser(t, db, users.User{ID: u.ID, Name: u.Name, Role: tokencheck.Role(u.Role), Active: u.Active, PasswordHash: standardHashes(t)[u.ID]})
	}
}

// InsertUser inserts the user, created now; the ID must be new.
func InsertUser(t *testing.T, db *Database, u users.User) {
	t.Helper()
	u.CreatedAt = time.Now().UTC()
	u.UpdatedAt = u.CreatedAt
	stored := users.NewUserRepository(db.DB)
	if _, found, err := stored.ByKey(context.Background(), u.ID); err != nil || found {
		t.Fatalf("given: user %s: the ID %s is there: %t (%v)", u.Name, u.ID, found, err)
	}
	if err := stored.Save(context.Background(), u); err != nil {
		t.Fatalf("given: user %s: %v", u.Name, err)
	}
}

// OpenSession inserts an open session of the user, created at the given time; the ID must be new.
func OpenSession(t *testing.T, db *Database, userID, sessionID string, createdAt time.Time) {
	t.Helper()
	session := users.Session{ID: sessionID, UserID: userID, CreatedAt: createdAt.UTC()}
	stored := users.NewSessionRepository(db.DB)
	if _, found, err := stored.ByKey(context.Background(), sessionID); err != nil || found {
		t.Fatalf("given: session: the ID %s is there: %t (%v)", sessionID, found, err)
	}
	if err := stored.Save(context.Background(), session); err != nil {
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
	DB      *Database
	Logs    *bytes.Buffer
	Env     map[string]string
}

// Option changes how Start builds the service.
type Option func(*startOptions)

type startOptions struct {
	env     map[string]string
	unset   []string
	noUsers bool
	keepDB  *Database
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
func OnDatabase(db *Database) Option { return func(o *startOptions) { o.keepDB = db } }

// WithOptions changes the extension points the service is built with (e.g. parts of TestProject).
func WithOptions(f func(*auth.Options)) Option { return func(o *startOptions) { f(&o.appOpts) } }

// WithHasher builds the service with another password hasher.
func WithHasher(h passwords.Hasher) Option { return func(o *startOptions) { o.appOpts.Hasher = h } }

// Prepare builds the database and environment like Start, but leaves the start to the test (auth.New).
func Prepare(t *testing.T, opts ...Option) (map[string]string, *Database, auth.Options) {
	t.Helper()
	o := startOptions{env: BaseEnv()}
	for _, opt := range opts {
		opt(&o)
	}
	db := o.keepDB
	if db == nil {
		db = ResetDatabase(t)
		if o.appOpts.Migrations != nil {
			MigrateProject(t, db, o.appOpts.Migrations)
		}
		if !o.noUsers {
			SeedUsers(t, db, StandardUsersOf(o.appOpts.RoleSet()))
			OpenSession(t, db, tokentest.Anna.ID, tokentest.AnnaSession, time.Now().Add(-time.Hour))
		}
	}
	o.env["DATABASE_URL"] = db.URL
	for _, k := range o.unset {
		delete(o.env, k)
	}
	return o.env, db, o.appOpts
}

// Start prepares the database (standard users, anna's open session) and starts the service.
func Start(t *testing.T, opts ...Option) *App {
	t.Helper()
	env, db, appOpts := Prepare(t, opts...)
	logs := &bytes.Buffer{}
	logger := observability.NewLogger(&syncWriter{w: logs}, observability.Service{Name: "auth-service", Version: "test", Environment: "test"})
	a, err := auth.New(context.Background(), func(k string) string { return env[k] }, logger, appOpts)
	if err != nil {
		t.Fatalf("given: service does not start: %v", err)
	}
	t.Cleanup(a.Close)
	return &App{App: a, Handler: a.Handler(), DB: db, Logs: logs, Env: env}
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

// IssuedToken is the token a login or renewal answers with, "" if none.
func IssuedToken(w *httptest.ResponseRecorder) string {
	var body struct {
		AccessToken string `json:"access_token"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &body)
	return body.AccessToken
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
	var events []StoredEvent
	if err := a.DB.Table(messaging.OutboxTable).Order(clause.OrderByColumn{Column: clause.Column{Name: "position"}}).Find(&events).Error; err != nil {
		t.Fatalf("reading the stored events: %v", err)
	}
	return events
}
