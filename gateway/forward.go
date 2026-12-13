package gateway

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"

	"github.com/ingogascher/go-service-kit/jsonhttp"
	"github.com/ingogascher/go-service-kit/observability"
	"github.com/ingogascher/go-service-kit/tokencheck"
)

// stateChanging are the methods that need the project's origin.
var stateChanging = map[string]bool{http.MethodPost: true, http.MethodPut: true, http.MethodPatch: true, http.MethodDelete: true}

// routeHandler checks origin, token and body of a request of the route and forwards it.
func (g *Gateway) routeHandler(route Route) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if stateChanging[r.Method] && !g.sameOrigin(r.Header.Get("Origin")) {
			jsonhttp.Error(w, http.StatusForbidden, "origin_not_allowed")
			return
		}
		token := ""
		if !route.Public {
			var ok bool
			if token, ok = g.authenticate(w, r); !ok {
				return
			}
		}
		if !g.bufferBody(w, r) {
			return
		}
		prepareUpstream(r, token, g.clients.ClientAddress(r))
		g.proxies[route.Upstream].ServeHTTP(w, r)
	})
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

// authenticate returns the token to pass on: the one of the cookie if valid, a renewed one if it expired within the
// idle timeout. Otherwise it answers (401, or 503 without keys or auth service) and returns false.
func (g *Gateway) authenticate(w http.ResponseWriter, r *http.Request) (string, bool) {
	c, err := r.Cookie(tokencheck.CookieName)
	if err != nil || c.Value == "" {
		jsonhttp.Error(w, http.StatusUnauthorized, "unauthorized")
		return "", false
	}
	id, err := g.verifier.Verify(r.Context(), c.Value)
	switch {
	case err == nil:
		return c.Value, true
	case errors.Is(err, tokencheck.ErrNoKeys):
		jsonhttp.Error(w, http.StatusServiceUnavailable, "keys_unavailable")
		return "", false
	case errors.Is(err, tokencheck.ErrExpired) && g.cfg.Now().Sub(id.ExpiresAt) <= g.cfg.IdleTimeout:
		return g.renew(w, r, c.Value)
	}
	jsonhttp.Error(w, http.StatusUnauthorized, "unauthorized")
	return "", false
}

// bufferBody reads the body up to the limit (413 beyond it), so the upstream gets it with a known length.
func (g *Gateway) bufferBody(w http.ResponseWriter, r *http.Request) bool {
	if r.ContentLength > g.cfg.MaxBodyBytes {
		jsonhttp.Error(w, http.StatusRequestEntityTooLarge, "body_too_large")
		return false
	}
	if r.Body == nil || r.Body == http.NoBody {
		return true
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, g.cfg.MaxBodyBytes+1))
	if err != nil {
		jsonhttp.Error(w, http.StatusBadRequest, "body_unreadable")
		return false
	}
	if int64(len(body)) > g.cfg.MaxBodyBytes {
		jsonhttp.Error(w, http.StatusRequestEntityTooLarge, "body_too_large")
		return false
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	r.ContentLength = int64(len(body))
	r.TransferEncoding = nil
	return true
}

// prepareUpstream sets what the upstream sees: the token only in the cookie (the renewed one, if any), no
// Authorization header, and the client address as X-Forwarded-For.
func prepareUpstream(r *http.Request, token, client string) {
	r.Header.Del("Authorization")
	if token != "" {
		cookies := r.Cookies()
		r.Header.Del("Cookie")
		for _, c := range cookies {
			if c.Name != tokencheck.CookieName {
				r.AddCookie(c)
			}
		}
		tokencheck.AddCookie(r, token)
	}
	r.Header.Set("X-Forwarded-For", client)
}

// reverseProxy forwards to the upstream base URL, keeping path and query.
func (g *Gateway) reverseProxy(target *url.URL) *httputil.ReverseProxy {
	return &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(target)
			pr.Out.Host = target.Host
			pr.Out.Header.Set("X-Forwarded-For", pr.In.Header.Get("X-Forwarded-For"))
		},
		Transport: observability.Transport(nil),
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			observability.Error(r.Context(), g.logger, "upstream unreachable", err, "event.name", "gateway.upstream_failed")
			jsonhttp.Error(w, http.StatusBadGateway, "upstream_unavailable")
		},
	}
}
