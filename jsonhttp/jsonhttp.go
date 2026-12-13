// Package jsonhttp writes and reads Plain JSON: bodies with Content-Type application/json and errors as
// {"error": "<code>"} or {"error": "<code>", "reason": "<reason>"}.
package jsonhttp

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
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

// NewServeMux is the router of a service: GET /healthz answers {"status": "ok"}, every path without a route
// {"error": "not_found"} (404). The service adds its routes.
func NewServeMux() *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		Write(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		Error(w, http.StatusNotFound, "not_found")
	})
	return mux
}
