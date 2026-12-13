// Package jsonhttp writes and reads Plain JSON: bodies with Content-Type application/json and errors as
// {"error": "<code>"} or {"error": "<code>", "reason": "<reason>"}.
package jsonhttp

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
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
}

// redirectType is the type of the handler http.ServeMux returns for a path it would redirect.
var redirectType = reflect.TypeOf(http.RedirectHandler("/", http.StatusTemporaryRedirect))

// ServeHTTP answers an unnormalized path with 404 and passes every other request to the routes.
func (m *ServeMux) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if unnormalized(r.URL.Path) || m.redirects(r) {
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
