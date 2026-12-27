package tokencheck_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/ingogascher/go-service-kit/jsonhttp"
	"github.com/ingogascher/go-service-kit/tokencheck"
	"github.com/ingogascher/go-service-kit/tokencheck/tokentest"
)

// answerCase is a case of TestIdentityHealthAndUnknownPaths: what the building block writes and the check of the
// answer.
type answerCase struct {
	name  string
	act   func(w http.ResponseWriter)
	check func(t *testing.T, w *httptest.ResponseRecorder)
}

func writeIdentity(mustChange bool) func(w http.ResponseWriter) {
	return func(w http.ResponseWriter) {
		id := tokencheck.Identity{UserID: tokentest.Anna.ID, Name: tokentest.Anna.Name, Role: tokencheck.RoleUser,
			SessionID: tokentest.AnnaSession, ExpiresAt: tokentest.Now.Add(tokentest.TokenTTL), MustChangePassword: mustChange}
		jsonhttp.Write(w, http.StatusOK, id.Body())
	}
}

func get(path string) func(w http.ResponseWriter) {
	return func(w http.ResponseWriter) {
		jsonhttp.NewServeMux().ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
	}
}

// identityWritten: 200, JSON with exactly user ID, name, role and must_change_password.
func identityWritten(mustChange bool) func(t *testing.T, w *httptest.ResponseRecorder) {
	return func(t *testing.T, w *httptest.ResponseRecorder) {
		if w.Code != http.StatusOK {
			t.Fatalf("status %d, want 200", w.Code)
		}
		var body map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatalf("body %q: %v", w.Body.String(), err)
		}
		want := map[string]any{"user_id": tokentest.Anna.ID, "name": tokentest.Anna.Name, "role": "user", "must_change_password": mustChange}
		if len(body) != len(want) || body["user_id"] != want["user_id"] || body["name"] != want["name"] || body["role"] != want["role"] ||
			body["must_change_password"] != want["must_change_password"] {
			t.Errorf("body %v, want %v", body, want)
		}
	}
}

func status(want int) func(t *testing.T, w *httptest.ResponseRecorder) {
	return func(t *testing.T, w *httptest.ResponseRecorder) {
		if w.Code != want {
			t.Errorf("status %d, want %d", w.Code, want)
		}
	}
}

// What the building block writes for every service: the identity answer, health and unknown paths (006 TC-066; the rows
// of the token cookie: 056 TC-004).
func TestIdentityHealthAndUnknownPaths(t *testing.T) {
	cases := []answerCase{
		{"write the identity of a user", writeIdentity(false), identityWritten(false)},
		{"write the identity of a user with a start password", writeIdentity(true), identityWritten(true)},
		{"GET health", get("/healthz"), status(http.StatusOK)},
		{"GET an unknown path", get("/nicht/eingetragen"), status(http.StatusNotFound)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: the building block
			w := httptest.NewRecorder()

			// when
			tc.act(w)

			// then
			tc.check(t, w)
		})
	}
}
