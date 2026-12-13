// Package gateway forwards the routes of the services.
package gateway

import "net/http"

// The upstream services.
const (
	UpstreamA = "service-a"
)

// Route is an entry of the route list.
type Route struct {
	Method   string
	Path     string
	Upstream string
	Public   bool
}

// Routes is the route list of the gateway.
var Routes = []Route{
	{http.MethodGet, "/a/", UpstreamA, false},
	{http.MethodPost, "/a/login", UpstreamA, true},
}

// Run forwards the routes.
func Run() {}
