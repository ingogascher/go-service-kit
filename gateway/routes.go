package gateway

import "net/http"

// Route is an entry of the route list: method and path pattern (net/http ServeMux syntax; a trailing slash covers
// the subtree), the upstream service, and whether it is reachable without a token.
type Route struct {
	Method   string
	Path     string
	Upstream string
	Public   bool
}

// Routes is the route list of the gateway. A new service adds its routes here and its URL in the configuration.
// Path patterns of the auth service are the paths of its contract.
var Routes = []Route{
	{http.MethodPost, "/auth/login", UpstreamAuth, true},
	{http.MethodPost, "/auth/refresh", UpstreamAuth, true},
	{http.MethodPost, "/auth/logout", UpstreamAuth, true},
	{http.MethodGet, "/auth/me", UpstreamAuth, false},
	{http.MethodPost, "/auth/password", UpstreamAuth, false},
	{http.MethodGet, "/auth/users", UpstreamAuth, false},
	{http.MethodPost, "/auth/users", UpstreamAuth, false},
	{http.MethodPost, "/auth/users/{id}/role", UpstreamAuth, false},
	{http.MethodPost, "/auth/users/{id}/deactivate", UpstreamAuth, false},
	{http.MethodPost, "/auth/users/{id}/reactivate", UpstreamAuth, false},
	{http.MethodPost, "/auth/users/{id}/password", UpstreamAuth, false},
	{http.MethodGet, "/beispiel/", UpstreamExample, false},
	{http.MethodPost, "/beispiel/", UpstreamExample, false},
	{http.MethodPut, "/beispiel/", UpstreamExample, false},
	{http.MethodPatch, "/beispiel/", UpstreamExample, false},
	{http.MethodDelete, "/beispiel/", UpstreamExample, false},
}
