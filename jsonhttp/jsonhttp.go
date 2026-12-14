// Package jsonhttp writes and reads Plain JSON: bodies with Content-Type application/json and errors as
// {"error": "<code>"} or {"error": "<code>", "reason": "<reason>"}.
package jsonhttp

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"reflect"
	"slices"
	"strings"
)

// Write writes v as JSON with the status.
func Write(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// Error writes {"error": code}.
func Error(w http.ResponseWriter, status int, code string) {
	Write(w, status, map[string]string{"error": code})
}

// ErrorWithReason writes {"error": code, "reason": reason}.
func ErrorWithReason(w http.ResponseWriter, status int, code, reason string) {
	Write(w, status, map[string]string{"error": code, "reason": reason})
}

// ErrTooLarge: the body is larger than allowed.
var ErrTooLarge = errors.New("jsonhttp: body too large")

// Decode reads a JSON body of at most maxBytes into v; unknown fields are ignored.
func Decode(r *http.Request, maxBytes int64, v any) error {
	if r.Body == nil {
		return errors.New("jsonhttp: no body")
	}
	dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, maxBytes))
	if err := dec.Decode(v); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			return ErrTooLarge
		}
		return fmt.Errorf("jsonhttp: %w", err)
	}
	return nil
}

// ServeMux is the router of a service: an http.ServeMux that answers an unnormalized path — an empty segment (//), a
// segment . or .. (also percent-encoded), or a path a route only knows with a trailing slash — with {"error":
// "not_found"} (404) instead of a redirect with an HTML body, and runs no route for it. The service adds its routes
// with Handle and HandleFunc of the embedded http.ServeMux.
type ServeMux struct {
	*http.ServeMux
	// EncodedSlashes lets a percent-encoded slash (%2F) inside a segment through: the path is checked segment by segment
	// as sent, and a segment stays unnormalized if it is empty or decodes to . or .. or to a part . or .. (%2E%2E%2F).
	// For the gateway, which forwards such paths (RabbitMQ names its default vhost %2F); a service keeps false.
	EncodedSlashes bool
}

// redirectType is the type of the handler http.ServeMux returns for a path it would redirect.
var redirectType = reflect.TypeOf(http.RedirectHandler("/", http.StatusTemporaryRedirect))

// ServeHTTP answers an unnormalized path with 404 and passes every other request to the routes.
func (m *ServeMux) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if m.unnormalized(r) || m.redirects(r) || m.slashChangesRoute(r) {
		Error(w, http.StatusNotFound, "not_found")
		return
	}
	m.ServeMux.ServeHTTP(w, r)
}

// redirects tells whether http.ServeMux would redirect the request: its path names a route only with a trailing
// slash. A route of the service is never a redirect handler of its own (the router serves JSON).
func (m *ServeMux) redirects(r *http.Request) bool {
	h, _ := m.Handler(r)
	return reflect.TypeOf(h) == redirectType
}

// slashChangesRoute tells whether, with EncodedSlashes, the path decoded (%2F as "/", cleaned) leads to another route
// than the path as sent — a service that decodes %2F before routing would land elsewhere than the gateway checked.
func (m *ServeMux) slashChangesRoute(r *http.Request) bool {
	if !m.EncodedSlashes || !strings.Contains(strings.ToUpper(r.URL.EscapedPath()), "%2F") {
		return false
	}
	decoded := path.Clean(r.URL.Path)
	if strings.HasSuffix(r.URL.Path, "/") && decoded != "/" {
		decoded += "/"
	}
	clone := r.Clone(r.Context())
	clone.URL.Path, clone.URL.RawPath = decoded, ""
	_, sent := m.Handler(r)
	_, asDecoded := m.Handler(clone)
	return sent != asDecoded
}

// unnormalized tells whether the path of the request is unnormalized, after EncodedSlashes.
func (m *ServeMux) unnormalized(r *http.Request) bool {
	if m.EncodedSlashes {
		return unnormalizedEncoded(r.URL.EscapedPath())
	}
	return unnormalized(r.URL.Path)
}

// unnormalizedEncoded tells whether a path as sent has an empty segment or a segment that decodes to . or .. or to a
// part . or .. between encoded slashes; a trailing slash is no empty segment.
func unnormalizedEncoded(escaped string) bool {
	segments := strings.Split(strings.TrimPrefix(escaped, "/"), "/")
	for i, s := range segments {
		if s == "" {
			if i < len(segments)-1 {
				return true
			}
			continue
		}
		decoded, err := url.PathUnescape(s)
		if err != nil || slices.Contains(strings.Split(decoded, "/"), ".") || slices.Contains(strings.Split(decoded, "/"), "..") {
			return true
		}
	}
	return false
}

// unnormalized tells whether the (decoded) path has an empty segment or a segment . or ..; a trailing slash is no
// empty segment.
func unnormalized(path string) bool {
	segments := strings.Split(strings.TrimPrefix(path, "/"), "/")
	for i, s := range segments {
		if s == "." || s == ".." || s == "" && i < len(segments)-1 {
			return true
		}
	}
	return false
}

// NewServeMux is the router of a service: GET /healthz answers {"status": "ok"}, every path without a route and every
// unnormalized path {"error": "not_found"} (404). The service adds its routes.
func NewServeMux() *ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		Write(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		Error(w, http.StatusNotFound, "not_found")
	})
	return &ServeMux{ServeMux: mux}
}
