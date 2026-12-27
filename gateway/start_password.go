package gateway

import (
	"net/http"
	"net/url"
	"strings"
)

// openWithStartPassword are the routes of the auth service a person reaches before the start password is changed: to
// change it, to ask who is signed in, to renew the sign-in and to end it. Everything else with sign-in is refused.
var openWithStartPassword = map[string]bool{"/auth/me": true, "/auth/password": true, refreshPath: true, logoutPath: true}

// reachableWithStartPassword tells whether the request goes to one of openWithStartPassword, told by the path as the
// auth service gets it.
func reachableWithStartPassword(route Route, r *http.Request) bool {
	if route.Upstream != UpstreamAuth {
		return false
	}
	path := r.URL.Path
	if route.StripPrefix {
		path, _ = pathWithoutPrefix(r.URL, route.Path)
	}
	return openWithStartPassword[path]
}

// pathWithoutPrefix is the path as the service of a prefix route gets it, decoded and as sent (encoded parts stay
// encoded): without as many segments as the prefix has, not without its text — the router matched them decoded, so the
// client may have encoded them otherwise (/admin/%64oku/a on /admin/doku/). The path is the prefix itself: "/".
func pathWithoutPrefix(sent *url.URL, routePath string) (path, rawPath string) {
	segments := strings.Count(strings.TrimSuffix(routePath, "/"), "/")
	rawPath = "/"
	if parts := strings.SplitN(strings.TrimPrefix(sent.EscapedPath(), "/"), "/", segments+1); len(parts) > segments {
		rawPath += parts[segments]
	}
	path, err := url.PathUnescape(rawPath)
	if err != nil {
		return sent.Path, sent.RawPath
	}
	return path, rawPath
}
