// Package app wires the auth service: configuration from the environment, database, signing keys, the first admin,
// and the routes of the features (login, refresh, logout, own user, password change, user management, JWKS).
package auth

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ingogascher/go-service-kit/clientaddr"
	"github.com/ingogascher/go-service-kit/jsonhttp"
	"github.com/ingogascher/go-service-kit/messaging"
	"github.com/ingogascher/go-service-kit/observability"
	"github.com/ingogascher/go-service-kit/postgres"
	"github.com/ingogascher/go-service-kit/server"
	"github.com/ingogascher/go-service-kit/tokencheck"

	"github.com/ingogascher/go-service-kit/auth/internal/features/jwks"
	"github.com/ingogascher/go-service-kit/auth/internal/features/login"
	"github.com/ingogascher/go-service-kit/auth/internal/features/logout"
	"github.com/ingogascher/go-service-kit/auth/internal/features/me"
	"github.com/ingogascher/go-service-kit/auth/internal/features/password"
	"github.com/ingogascher/go-service-kit/auth/internal/features/refresh"
	"github.com/ingogascher/go-service-kit/auth/internal/features/usermanagement"
	"github.com/ingogascher/go-service-kit/auth/internal/shared/db"
	"github.com/ingogascher/go-service-kit/auth/internal/shared/passwords"
	"github.com/ingogascher/go-service-kit/auth/internal/shared/signedin"
	"github.com/ingogascher/go-service-kit/auth/internal/shared/throttle"
	"github.com/ingogascher/go-service-kit/auth/internal/shared/tokens"
	"github.com/ingogascher/go-service-kit/auth/internal/shared/users"
	"github.com/ingogascher/go-service-kit/auth/internal/shared/web"
)

// App is the started service.
type App struct {
	pool    *pgxpool.Pool
	handler http.Handler
	table   []tokencheck.Route
	events  *messaging.Client
	stop    context.CancelFunc
	sending sync.WaitGroup
	closing sync.Once
}

// New reads the configuration, opens the database (migrated before by the migrate command), loads the signing keys
// and creates the first admin if there is no user yet. Missing or invalid settings are an error naming the variable
// or the violated rule: the service does not start.
func New(ctx context.Context, getenv func(string) string, logger *slog.Logger, opts Options) (*App, error) {
	if err := opts.Validate(); err != nil {
		return nil, err
	}
	cfg, err := loadConfig(getenv)
	lifetimes, lifeErr := opts.SessionLifetimes(getenv)
	cfg.lifetimes = lifetimes
	mq, mqErr := messaging.ConfigFromEnv(getenv, logger)
	if err := errors.Join(err, lifeErr, mqErr); err != nil {
		return nil, err
	}
	hasher := opts.hasher()
	pool, err := postgres.Open(ctx, cfg.databaseURL)
	if err != nil {
		return nil, err
	}
	// Events of changes to users: stored with the change, sent by the outbox once RabbitMQ confirms (S-008).
	events := messaging.Connect(ctx, mq)
	outbox := messaging.NewOutbox(pool, events)
	runCtx, stop := context.WithCancel(context.WithoutCancel(ctx))
	a := &App{pool: pool, events: events, stop: stop}
	a.sending.Go(func() { outbox.Run(runCtx) })
	store := users.NewStore(pool, outbox, opts.OnUserChange)
	if err := checkStoredRoles(ctx, pool, opts.RoleSet()); err != nil {
		a.Close()
		return nil, err
	}
	if err := createFirstAdmin(ctx, cfg, store, hasher, opts.PasswordRule, logger); err != nil {
		a.Close()
		return nil, err
	}
	dummy, err := dummyHash(hasher)
	if err != nil {
		a.Close()
		return nil, err
	}
	a.handler, a.table, err = routes(cfg, opts, store, hasher, dummy, logger)
	if err != nil {
		a.Close()
		return nil, err
	}
	return a, nil
}

// createFirstAdmin creates the admin of the project environment if there is no user.
func createFirstAdmin(ctx context.Context, cfg config, store *users.Store, hasher passwords.Hasher, rule passwords.Rule,
	logger *slog.Logger) error {
	n, err := store.Count(ctx)
	if err != nil || n > 0 {
		return err
	}
	var missing []error
	if cfg.adminName == "" {
		missing = append(missing, errors.New("AUTH_INITIAL_ADMIN_NAME is required while there is no user"))
	}
	if cfg.adminPassword == "" {
		missing = append(missing, errors.New("AUTH_INITIAL_ADMIN_PASSWORD is required while there is no user"))
	}
	if len(missing) > 0 {
		return errors.Join(missing...)
	}
	if err := users.CheckName(cfg.adminName); err != nil {
		return fmt.Errorf("AUTH_INITIAL_ADMIN_NAME: %w", err)
	}
	if err := passwords.Check(rule, cfg.adminName, cfg.adminPassword); err != nil {
		return fmt.Errorf("AUTH_INITIAL_ADMIN_PASSWORD: %w", err)
	}
	hash, err := hasher.Hash(cfg.adminPassword)
	if err != nil {
		return err
	}
	admin, err := store.Create(ctx, cfg.adminName, tokencheck.RoleAdmin, hash)
	if err != nil {
		return fmt.Errorf("first admin: %w", err)
	}
	web.Event(ctx, logger, "auth.first_admin_created", admin.ID, web.ResultSuccess)
	return nil
}

// dummyHash is the hash of a random password, verified for unknown names.
func dummyHash(hasher passwords.Hasher) (string, error) {
	random := make([]byte, 24)
	if _, err := rand.Read(random); err != nil {
		return "", err
	}
	return hasher.Hash(base64.RawStdEncoding.EncodeToString(random))
}

// ownKeys is the key source of the service's own tokens: the current and the previous key.
type ownKeys map[string]ed25519.PublicKey

func (k ownKeys) FetchKeys(context.Context) (map[string]ed25519.PublicKey, error) { return k, nil }

// routes is the handler of the service and the route table it registers.
func routes(cfg config, opts Options, store *users.Store, hasher passwords.Hasher, dummy string, logger *slog.Logger) (http.Handler, []tokencheck.Route, error) {
	set := opts.RoleSet()
	claims := opts.claimSource(store.Pool())
	keys := ownKeys{cfg.current.ID: cfg.current.Public()}
	if cfg.previous != nil {
		keys[cfg.previous.ID] = cfg.previous.Public()
	}
	verifier := tokencheck.NewVerifier(keys, tokencheck.Config{Issuer: cfg.issuer, Roles: set})
	_ = verifier.LoadKeys(context.Background()) // in memory, cannot fail
	issuer := tokens.NewIssuer(cfg.current, cfg.issuer, cfg.lifetimes.TokenTTL, time.Now)
	clients := clientaddr.Resolver{TrustedProxies: cfg.trustedProxies}
	brake := throttle.New(throttle.Limits{PerName: cfg.failuresPerName, PerAddress: cfg.failuresPerAddr, Window: cfg.failureWindow}, time.Now)
	manage := &usermanagement.Handlers{Users: store, Hasher: hasher, Logger: logger, Roles: set, Rule: opts.PasswordRule}
	signIn := &login.Handler{
		Users: store, Hasher: hasher, Brake: brake, Clients: clients, Issuer: issuer, Logger: logger,
		Slots: make(chan struct{}, cfg.maxConcurrent), DummyHash: dummy, Claims: claims,
	}
	renew := &refresh.Handler{
		Service: refresh.NewService(refresh.PostgresStore{Pool: store.Pool()}, verifier, issuer,
			refresh.Rules{MaxAge: cfg.lifetimes.SessionMaxAge, IdleTimeout: cfg.lifetimes.IdleTimeout}, time.Now).WithClaims(claims),
		Logger: logger,
	}
	signOut := &logout.Handler{Users: store, Verifier: verifier, Logger: logger}
	changePassword := &password.Handler{Users: store, Hasher: hasher, Brake: brake, Clients: clients, Logger: logger, Rule: opts.PasswordRule}
	admin := []tokencheck.Role{tokencheck.RoleAdmin}

	// The route table: every route with the roles allowed (none: without sign-in, the token is checked by the
	// handler itself or there is none). The overview of the service reads it (make docs).
	table := []tokencheck.Route{
		{Pattern: "GET /.well-known/jwks.json", Public: true, Handler: jwks.Handler(keys)},
		{Pattern: "POST /auth/login", Public: true, Handler: signIn},
		{Pattern: "POST /auth/refresh", Public: true, Handler: renew},
		{Pattern: "POST /auth/logout", Public: true, Handler: signOut},
		{Pattern: "GET /auth/me", Roles: set, Handler: http.HandlerFunc(me.Handler)},
		{Pattern: "POST /auth/password", Roles: set, Handler: changePassword},
		{Pattern: "GET /auth/users", Roles: admin, Handler: http.HandlerFunc(manage.List)},
		{Pattern: "POST /auth/users", Roles: admin, Handler: http.HandlerFunc(manage.Create)},
		{Pattern: "POST /auth/users/{id}/role", Roles: admin, Handler: http.HandlerFunc(manage.ChangeRole)},
		{Pattern: "POST /auth/users/{id}/deactivate", Roles: admin, Handler: http.HandlerFunc(manage.Deactivate)},
		{Pattern: "POST /auth/users/{id}/reactivate", Roles: admin, Handler: http.HandlerFunc(manage.Reactivate)},
		{Pattern: "POST /auth/users/{id}/password", Roles: admin, Handler: http.HandlerFunc(manage.ResetPassword)},
	}
	mux := jsonhttp.NewServeMux()
	if err := tokencheck.Register(mux, verifier, signedin.Check{Users: store, Logger: logger}.Routes(table, "GET /auth/me")); err != nil {
		return nil, nil, err
	}
	return observability.Middleware(logger, mux), table, nil
}

// Handler is the HTTP handler of the service.
func (a *App) Handler() http.Handler { return a.handler }

// RoutePatterns are the patterns ("POST /auth/login") of the route table the handler serves, in its order.
func (a *App) RoutePatterns() []string {
	patterns := make([]string, len(a.table))
	for i, route := range a.table {
		patterns[i] = route.Pattern
	}
	return patterns
}

// Close stops sending events, closes the connection to RabbitMQ and releases the database pool; stored events not
// yet sent go out after the next start.
func (a *App) Close() {
	a.closing.Do(func() {
		a.stop()
		a.sending.Wait()
		a.events.Close()
		a.pool.Close()
	})
}

// Run starts the service from the environment with the log after the log contract on out and serves on
// LISTEN_ADDRESS (default :8080) until ctx ends.
func Run(ctx context.Context, getenv func(string) string, out io.Writer, opts Options) error {
	service, err := observability.ServiceFromEnv(getenv)
	if err != nil {
		return err
	}
	logger := observability.NewLogger(out, service)
	shutdownTracing, err := observability.SetupTracing(ctx, logger, service, getenv)
	if err != nil {
		return err
	}
	defer func() { _ = shutdownTracing(context.WithoutCancel(ctx)) }()
	a, err := New(ctx, getenv, logger, opts)
	if err != nil {
		observability.Error(ctx, logger, "auth service does not start", err)
		return err
	}
	defer a.Close()
	return server.Serve(ctx, logger, server.ListenAddress(getenv), a.Handler())
}

// Migrate applies the database migrations (command migrate): first the module's, then the project's (opts.Migrations),
// each with its own bookkeeping.
func Migrate(ctx context.Context, getenv func(string) string, out io.Writer, opts Options) error {
	pool, logger, err := openForCommand(ctx, getenv, out)
	if err != nil {
		return err
	}
	defer pool.Close()
	if err := db.Run(ctx, pool, db.Module(), db.Project(opts.Migrations)); err != nil {
		observability.Error(ctx, logger, "migration failed", err)
		return err
	}
	logger.InfoContext(ctx, "migrations applied", "event.name", "db.migrated")
	return nil
}

// openForCommand is the database and the log of a command that ends by itself (migrate, seed), from the environment.
func openForCommand(ctx context.Context, getenv func(string) string, out io.Writer) (*pgxpool.Pool, *slog.Logger, error) {
	service, err := observability.ServiceFromEnv(getenv)
	if err != nil {
		return nil, nil, err
	}
	databaseURL := getenv("DATABASE_URL")
	if databaseURL == "" {
		return nil, nil, errors.New("DATABASE_URL is required")
	}
	pool, err := postgres.Open(ctx, databaseURL)
	return pool, observability.NewLogger(out, service), err
}

// checkStoredRoles refuses the start while a user has a role outside the role set; the error names the role, never a
// user (S-027).
func checkStoredRoles(ctx context.Context, pool *pgxpool.Pool, set []tokencheck.Role) error {
	names := make([]string, len(set))
	for i, r := range set {
		names[i] = string(r)
	}
	var role string
	err := pool.QueryRow(ctx, "SELECT role FROM users WHERE NOT (role = ANY($1)) ORDER BY role LIMIT 1", names).Scan(&role)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return fmt.Errorf("auth: a user has the role %q, which is not in the role set", role)
}
