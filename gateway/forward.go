package gateway

import (
	"errors"
	"io"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	"github.com/ingogascher/go-service-kit/jsonhttp"
	"github.com/ingogascher/go-service-kit/observability"
	"github.com/ingogascher/go-service-kit/tokencheck"
)

// statusClientClosedRequest is the status of a request whose client left before the answer (as nginx names it).
const statusClientClosedRequest = 499

// stateChanging are the methods that need the project's origin.
var stateChanging = map[string]bool{http.MethodPost: true, http.MethodPut: true, http.MethodPatch: true, http.MethodDelete: true}

// routeHandler checks origin, token, roles and body of a request of the route and forwards it; the body streams to
// the service.
func (g *Gateway) routeHandler(route Route) http.Handler {
	limit := g.cfg.MaxBodyBytes
	if route.MaxBodyBytes != nil {
		limit = *route.MaxBodyBytes
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if (stateChanging[r.Method] || isUpgrade(r)) && !g.sameOrigin(r.Header.Get("Origin")) {
			jsonhttp.Error(w, http.StatusForbidden, "origin_not_allowed")
			return
		}
		token := ""
		if !route.Public {
			var id tokencheck.Identity
			var ok bool
			if token, id, ok = g.authenticate(w, r); !ok {
				return
			}
			if len(route.Roles) > 0 && !tokencheck.InSet(id.Role, route.Roles) {
				jsonhttp.Error(w, http.StatusForbidden, "forbidden")
				return
			}
		}
		if r.ContentLength > limit {
			jsonhttp.Error(w, http.StatusRequestEntityTooLarge, "body_too_large")
			return
		}
		if route.ReadTimeout != nil {
			// The read timeout of the server bounds head and body from the start of the request; the route's own one
			// replaces it for the body — only after origin, token and roles passed, so a refused
			// client keeps the short one. Not supported (no connection below, e.g. in tests): nothing to extend.
			_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(*route.ReadTimeout))
		}
		limitBody(w, r, limit)
		prepareUpstream(r, route, token, g.clients.ClientAddress(r))
		g.proxies[route.Upstream].ServeHTTP(w, withSessionPath(withClientAnswer(r, w), sessionPath(route, r)))
	})
}

// isUpgrade tells whether the request asks to switch the connection to WebSocket (Connection names "upgrade",
// Upgrade is "websocket"). Another upgrade (h2c of curl --http2) counts as a plain request: browsers cannot send it.
func isUpgrade(r *http.Request) bool {
	return connectionNamesUpgrade(r.Header.Values("Connection")) && strings.EqualFold(r.Header.Get("Upgrade"), "websocket")
}

// connectionNamesUpgrade tells whether one of the comma-separated tokens of the Connection headers is "upgrade".
func connectionNamesUpgrade(values []string) bool {
	for _, v := range values {
		for token := range strings.SplitSeq(v, ",") {
			if strings.EqualFold(strings.TrimSpace(token), "upgrade") {
				return true
			}
		}
	}
	return false
}

// sameOrigin compares an Origin header with the project address (scheme, host, port).
func (g *Gateway) sameOrigin(origin string) bool {
	if origin == "" {
		return false
	}
	u, err := url.Parse(origin)
	if err != nil {
		return false
	}
	return strings.EqualFold(u.Scheme, g.cfg.ProjectURL.Scheme) && strings.EqualFold(u.Host, g.cfg.ProjectURL.Host)
}

// authenticate returns the token to pass on and its identity: the one of the cookie if valid, a renewed one if it
// expired within the idle timeout. Otherwise it answers (401, or 503 without keys or auth service) and returns false.
func (g *Gateway) authenticate(w http.ResponseWriter, r *http.Request) (string, tokencheck.Identity, bool) {
	token := tokenOfCookie(r)
	if token == "" {
		jsonhttp.Error(w, http.StatusUnauthorized, "unauthorized")
		return "", tokencheck.Identity{}, false
	}
	id, err := g.verifier.Verify(r.Context(), token)
	switch {
	case err == nil:
		return token, id, true
	case errors.Is(err, tokencheck.ErrNoKeys):
		jsonhttp.Error(w, http.StatusServiceUnavailable, "keys_unavailable")
		return "", tokencheck.Identity{}, false
	case errors.Is(err, tokencheck.ErrExpired) && g.cfg.Now().Sub(id.ExpiresAt) <= g.cfg.IdleTimeout:
		return g.renew(w, r, token)
	}
	jsonhttp.Error(w, http.StatusUnauthorized, "unauthorized")
	return "", tokencheck.Identity{}, false
}

// requestBody is the body of a request on its way to the service, at most the limit of its route. It remembers why
// reading ended early, so the gateway answers 413 (limit) or 400 (client) instead of 502.
type requestBody struct {
	io.ReadCloser
	tooLarge   atomic.Bool
	unreadable atomic.Bool
}

func (b *requestBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if err != nil && !errors.Is(err, io.EOF) {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			b.tooLarge.Store(true)
		} else {
			b.unreadable.Store(true)
		}
	}
	return n, err
}

// limitBody lets at most limit bytes of the body through to the service; the body is streamed, never held in memory.
func limitBody(w http.ResponseWriter, r *http.Request, limit int64) {
	if r.Body == nil || r.Body == http.NoBody {
		return
	}
	r.Body = &requestBody{ReadCloser: http.MaxBytesReader(w, r.Body, limit)}
}

// prepareUpstream sets what the upstream sees: no token cookie, the Authorization header of its route
// (setAuthorization), no X-Forwarded-Prefix of the client, the path without the prefix of a prefix route, and the client
// address as X-Forwarded-For. token is the checked token ("" on a public route).
func prepareUpstream(r *http.Request, route Route, token, client string) {
	r.Header.Del("X-Forwarded-Prefix")
	if route.StripPrefix {
		stripPrefix(r, route.Path)
	}
	fromCookie := tokenOfCookie(r)
	dropTokenCookie(r.Header)
	if path := sessionPath(route, r); path == refreshPath || path == logoutPath {
		// The auth service decides about this token itself, also about an expired one.
		route = Route{}
		if token == "" {
			token = fromCookie
		}
	}
	setAuthorization(r, route, token)
	r.Header.Set("X-Forwarded-For", client)
}

// setAuthorization gives the service the token as bearer token, replacing an Authorization header of the client. A route
// that passes the one of the client leaves it; a route without token and a public one get none.
func setAuthorization(r *http.Request, route Route, token string) {
	switch {
	case route.PassAuthorization:
	case route.WithoutToken || token == "":
		r.Header.Del("Authorization")
	default:
		tokencheck.SetBearer(r, token)
	}
}

// stripPrefix removes the path of the prefix route (without its trailing slash) from the path as sent — encoded parts
// stay encoded — and names it in X-Forwarded-Prefix. The path is the prefix itself: "/". It removes as many segments
// as the prefix has, not its text: the router matched them decoded, so the client may have encoded them otherwise
// (/admin/%64oku/a on /admin/doku/).
func stripPrefix(r *http.Request, routePath string) {
	prefix := strings.TrimSuffix(routePath, "/")
	segments := strings.Count(prefix, "/")
	rest := "/"
	if parts := strings.SplitN(strings.TrimPrefix(r.URL.EscapedPath(), "/"), "/", segments+1); len(parts) > segments {
		rest += parts[segments]
	}
	if path, err := url.PathUnescape(rest); err == nil {
		r.URL.Path, r.URL.RawPath = path, rest
	}
	r.Header.Set("X-Forwarded-Prefix", prefix)
}

// reverseProxy forwards to the upstream base URL, keeping path and query.
func (g *Gateway) reverseProxy(target *url.URL) *httputil.ReverseProxy {
	return &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(target)
			pr.Out.Host = target.Host
			pr.Out.Header.Set("X-Forwarded-For", pr.In.Header.Get("X-Forwarded-For"))
		},
		Transport:      observability.Transport(nil),
		ErrorHandler:   g.upstreamFailed,
		ModifyResponse: g.serviceAnswered,
	}
}

// upstreamFailed answers a forward that ended without an answer of the service: 413 if the body went over the limit of
// its route, 400 if the client did not deliver it (too slow, broken), else 502 (also a login or renewal without token). A client that has left gets none: the
// status 499 stands only in the log line and the span.
func (g *Gateway) upstreamFailed(w http.ResponseWriter, r *http.Request, err error) {
	if body, ok := r.Body.(*requestBody); ok {
		switch {
		case body.tooLarge.Load():
			jsonhttp.Error(w, http.StatusRequestEntityTooLarge, "body_too_large")
			return
		case body.unreadable.Load() && !observability.ClientLeft(r):
			jsonhttp.Error(w, http.StatusBadRequest, "body_unreadable")
			return
		}
	}
	if observability.ClientLeft(r) {
		w.WriteHeader(statusClientClosedRequest)
		return
	}
	observability.Error(r.Context(), g.logger, "no usable answer of the upstream", err, "event.name", "gateway.upstream_failed")
	jsonhttp.Error(w, http.StatusBadGateway, "upstream_unavailable")
}
