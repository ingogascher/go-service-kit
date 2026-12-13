// Package jsonhttptest checks answers of the jsonhttp router in tests.
package jsonhttptest

import (
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
)

// IsNotFound tells whether the answer is the JSON 404 of the router: status 404, Content-Type application/json, body
// exactly {"error": "not_found"} and no Location header.
func IsNotFound(w *httptest.ResponseRecorder) bool {
	var body map[string]any
	return w.Code == http.StatusNotFound && w.Header().Get("Content-Type") == "application/json" &&
		json.Unmarshal(w.Body.Bytes(), &body) == nil && maps.Equal(body, map[string]any{"error": "not_found"}) &&
		w.Header().Get("Location") == ""
}
