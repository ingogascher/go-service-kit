package tokencheck_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ingogascher/go-service-kit/tokencheck"
	"github.com/ingogascher/go-service-kit/tokencheck/tokentest"
)

// recorder is a handler that keeps the identity it was called with.
type recorder struct {
	called   bool
	identity tokencheck.Identity
}

func (h *recorder) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.called = true
	h.identity, _ = tokencheck.IdentityFrom(r.Context())
	w.WriteHeader(http.StatusOK)
}

// guarded returns a handler behind RequireRoles with a verifier that knows K1.
func guarded(t *testing.T, roles ...tokencheck.Role) (http.Handler, *recorder) {
	t.Helper()
	v := verifierWith(t, tokentest.NewSource(tokentest.K1), tokentest.NewClock())
	rec := &recorder{}
	return tokencheck.RequireRoles(v, roles...)(rec), rec
}

func request(method, target, cookie, bearer string) *http.Request {
	r := httptest.NewRequest(method, target, nil)
	if cookie != "" {
		tokencheck.AddCookie(r, cookie)
	}
	if bearer != "" {
		r.Header.Set("Authorization", "Bearer "+bearer)
	}
	return r
}

// The token comes from the cookie or the Authorization header; two different ones are rejected.
func TestRequireRolesTakesTokenFromCookieOrHeader(t *testing.T) {
	std := tokentest.Sign(tokentest.K1, tokentest.Standard())
	t3 := tokentest.Sign(tokentest.K1, tokentest.For(tokentest.Gast, tokentest.GastSession))
	cases := []struct {
		name, cookie, header string
		wantStatus           int
	}{
		{"cookie only", std, "", http.StatusOK},
		{"header only", "", std, http.StatusOK},
		{"both the same", std, std, http.StatusOK},
		{"both different", std, t3, http.StatusUnauthorized},
		{"none", "", "", http.StatusUnauthorized},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: the verifier knows K1; a second valid token T3 of gast
			h, rec := guarded(t, tokencheck.AllRoles...)
			w := httptest.NewRecorder()

			// when
			h.ServeHTTP(w, request(http.MethodGet, "/", tc.cookie, tc.header))

			// then
			if w.Code != tc.wantStatus {
				t.Fatalf("status %d, want %d", w.Code, tc.wantStatus)
			}
			if tc.wantStatus == http.StatusOK && rec.identity.UserID != tokentest.Anna.ID {
				t.Fatalf("identity %+v, want anna", rec.identity)
			}
		})
	}
}

// Who the user is comes only from the verified token, never from headers, query or body.
func TestRequireRolesIgnoresIdentityOutsideTheToken(t *testing.T) {
	std := tokentest.Sign(tokentest.K1, tokentest.Standard())
	cases := []struct {
		name  string
		build func() *http.Request
	}{
		{"headers", func() *http.Request {
			r := request(http.MethodGet, "/", std, "")
			r.Header.Set("X-User-Id", tokentest.Admin.ID)
			r.Header.Set("X-User-Role", "admin")
			return r
		}},
		{"query", func() *http.Request {
			return request(http.MethodGet, "/?user_id="+tokentest.Admin.ID+"&role=admin", std, "")
		}},
		{"json body", func() *http.Request {
			r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(
				`{"user_id":"`+tokentest.Admin.ID+`","name":"admin","role":"admin"}`))
			r.Header.Set("Content-Type", "application/json")
			tokencheck.AddCookie(r, std)
			return r
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: a request with the standard token and an additional claim to be admin
			h, rec := guarded(t, tokencheck.AllRoles...)
			r := tc.build()

			// when
			h.ServeHTTP(httptest.NewRecorder(), r)

			// then
			if rec.identity.UserID != tokentest.Anna.ID || rec.identity.Role != tokencheck.RoleUser {
				t.Fatalf("identity %+v, want anna with role user", rec.identity)
			}
		})
	}
}

// Each route decides which roles may use it; another role gets 403.
func TestRequireRolesPerRoute(t *testing.T) {
	cases := []struct {
		name       string
		role       string
		route      []tokencheck.Role
		wantStatus int
	}{
		{"admin on admin route", "admin", []tokencheck.Role{tokencheck.RoleAdmin}, http.StatusOK},
		{"user on admin route", "user", []tokencheck.Role{tokencheck.RoleAdmin}, http.StatusForbidden},
		{"guest on admin route", "guest", []tokencheck.Role{tokencheck.RoleAdmin}, http.StatusForbidden},
		{"guest on all-roles route", "guest", tokencheck.AllRoles, http.StatusOK},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: a route for the roles of the case
			h, _ := guarded(t, tc.route...)
			token := tokentest.Sign(tokentest.K1, tokentest.Standard().With("role", tc.role))
			w := httptest.NewRecorder()

			// when
			h.ServeHTTP(w, request(http.MethodGet, "/", token, ""))

			// then
			if w.Code != tc.wantStatus {
				t.Fatalf("status %d, want %d", w.Code, tc.wantStatus)
			}
		})
	}
}
