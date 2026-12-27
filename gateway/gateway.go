// Package gateway is the public entrance of the project: it forwards only the routes of its route list, lets a request
// through to a service only with a valid token in the cookie (renewing an expired one within the idle timeout at the
// auth service) and, on a route with roles, only with one of them; a person with a start password reaches only the routes
// to change it; it checks the origin of state-changing and upgrade
// requests and streams the body up to the limit of the route. The token cookie ends here: a service gets the token as
// bearer token (or none, Route.WithoutToken), and the gateway alone sets and clears the cookie, from the answers of the
// auth service to login, renewal and logout. Where one role or a fixed group of roles decides, the
// gateway checks it; a service that treats roles differently on one route checks the token itself.
package gateway

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httputil"
	"net/url"
	"time"

	"github.com/ingogascher/go-service-kit/clientaddr"
	"github.com/ingogascher/go-service-kit/jsonhttp"
	"github.com/ingogascher/go-service-kit/observability"
	"github.com/ingogascher/go-service-kit/tokencheck"
)

// UpstreamAuth is the name of the auth service in the route table and the configuration: the gateway fetches its
// public keys and renews tokens there.
const UpstreamAuth = "auth-service"

// Config of the gateway.
type Config struct {
	// ProjectURL is the public address of the project (scheme://host[:port]); origin check and Secure follow it.
	ProjectURL *url.URL
	// AdditionalOrigins are further addresses (scheme://host[:port]) state-changing and upgrade requests may come from,
	// e.g. the former one while a project moves. The cookies follow ProjectURL alone.
	AdditionalOrigins []*url.URL
	// Upstreams maps the service names of the route list to their internal base URLs.
	Upstreams map[string]*url.URL
	// Issuer of the tokens.
	Issuer string
	// Roles is the role set of the project (nil: admin, user, guest); a token of another role is invalid.
	Roles []tokencheck.Role
	// IdleTimeout: an expired token is renewed if it expired at most this long ago.
	IdleTimeout time.Duration
	// MaxBodyBytes is the largest accepted request body.
	MaxBodyBytes int64
	// TrustedProxies whose X-Forwarded-For counts (addresses or names).
	TrustedProxies []string
	// KeyRefreshInterval: the public keys are fetched again at the latest after this.
	KeyRefreshInterval time.Duration
	// Now is the clock (default time.Now).
	Now func() time.Time
}

// Gateway is the configured entrance.
type Gateway struct {
	cfg      Config
	logger   *slog.Logger
	verifier *tokencheck.Verifier
	client   *http.Client
	clients  clientaddr.Resolver
	cookies  cookies
	proxies  map[string]*httputil.ReverseProxy
	routes   []Route
}

// New builds the gateway with its route table; it fetches no key yet (LoadKeys). A configuration or route table that
// is invalid, contradictory or incomplete is an error naming the setting or the route: the gateway does not start.
func New(cfg Config, routes []Route, logger *slog.Logger) (*Gateway, error) {
	if err := check(cfg, routes); err != nil {
		return nil, err
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	client := &http.Client{Transport: observability.Transport(nil), Timeout: 10 * time.Second}
	jwks := tokencheck.JWKSSource{URL: cfg.Upstreams[UpstreamAuth].JoinPath("/.well-known/jwks.json").String(), Client: client}
	g := &Gateway{
		cfg:      cfg,
		logger:   logger,
		verifier: tokencheck.NewVerifier(jwks, tokencheck.Config{Issuer: cfg.Issuer, Roles: cfg.Roles, RefreshInterval: cfg.KeyRefreshInterval, Now: cfg.Now}),
		client:   client,
		clients:  clientaddr.Resolver{TrustedProxies: cfg.TrustedProxies},
		cookies:  cookies{secure: cfg.ProjectURL.Scheme == "https", idleTimeout: cfg.IdleTimeout, now: cfg.Now},
		proxies:  map[string]*httputil.ReverseProxy{},
		routes:   routes,
	}
	for name, target := range cfg.Upstreams {
		g.proxies[name] = g.reverseProxy(target)
	}
	return g, nil
}

// Handler is the HTTP handler of the gateway.
func (g *Gateway) Handler() http.Handler {
	mux := jsonhttp.NewServeMux()
	mux.EncodedSlashes = true
	for _, route := range g.routes {
		mux.Handle(route.Method+" "+route.Path, g.routeHandler(route))
	}
	return observability.Middleware(g.logger, securityHeaders(mux))
}

// LoadKeys fetches the public keys of the auth service now.
func (g *Gateway) LoadKeys(ctx context.Context) error {
	return g.verifier.LoadKeys(ctx)
}
