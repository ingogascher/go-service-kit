package gateway_test

import (
	"bytes"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ingogascher/go-service-kit/tokencheck/tokentest"

	"github.com/ingogascher/go-service-kit/gateway"
	"github.com/ingogascher/go-service-kit/gateway/internal/support"
)

const (
	examplePath = "/beispiel/identity"
	loginPath   = "/auth/login"
)

func reachedAny(s *support.Setup) bool {
	return len(s.Auth.Requests()) > 0 || len(s.Service.Requests()) > 0
}

// followed follows a redirect of the gateway once, without a token.
func followed(s *support.Setup, w *httptest.ResponseRecorder) *httptest.ResponseRecorder {
	if w.Code < 300 || w.Code >= 400 {
		return nil
	}
	loc, err := url.Parse(w.Header().Get("Location"))
	if err != nil {
		return nil
	}
	return s.Do(support.Request(http.MethodGet, loc.RequestURI(), "", nil))
}

// Only routes of the route list get through; without a token only health and the sign-in routes.
func TestOnlyRoutesOfTheListWithoutTokenOnlyHealthAndSignIn(t *testing.T) {
	cases := []struct {
		name       string
		method     string
		path       string
		token      string
		wantStatus int  // 0: not checked
		wantAuth   bool // reaches the fake auth service
		trick      bool // path trick: no 2xx, no fake, a redirect leads to 401
	}{
		{"route not in the list", http.MethodGet, "/nicht/da", support.StandardToken, http.StatusNotFound, false, false},
		{"method not registered", http.MethodGet, loginPath, "", http.StatusNotFound, false, false},
		{"health without token", http.MethodGet, "/healthz", "", http.StatusOK, false, false},
		{"login without token", http.MethodPost, loginPath, "", 0, true, false},
		{"refresh without token", http.MethodPost, "/auth/refresh", "", 0, true, false},
		{"logout without token", http.MethodPost, "/auth/logout", "", 0, true, false},
		{"own user without token", http.MethodGet, "/auth/me", "", http.StatusUnauthorized, false, false},
		{"example service without token", http.MethodGet, examplePath, "", http.StatusUnauthorized, false, false},
		{"dot-dot from login to example", http.MethodGet, loginPath + "/../.." + examplePath, "", 0, false, true},
		{"encoded dot-dot from login to example", http.MethodGet, loginPath + "/%2e%2e/%2e%2e" + examplePath, "", 0, false, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: the gateway with its route list and both fakes; origin of state-changing requests is the project
			s := support.NewGateway(t)

			// when
			w := s.Do(support.Request(tc.method, tc.path, tc.token, nil))

			// then
			if tc.trick {
				if w.Code >= 200 && w.Code < 300 {
					t.Fatalf("path trick answered %d", w.Code)
				}
				if next := followed(s, w); next != nil && next.Code != http.StatusUnauthorized {
					t.Fatalf("redirect target answered %d, want 401", next.Code)
				}
				if reachedAny(s) {
					t.Fatal("a fake was reached")
				}
				return
			}
			if tc.wantStatus != 0 && w.Code != tc.wantStatus {
				t.Fatalf("status %d, want %d", w.Code, tc.wantStatus)
			}
			if tc.wantAuth {
				if len(s.Auth.Requests()) != 1 {
					t.Fatalf("fake auth service got %d requests, want 1", len(s.Auth.Requests()))
				}
			} else if reachedAny(s) {
				t.Fatal("a fake was reached")
			}
		})
	}
}

// The token counts only from the cookie; a valid one is passed on to the service.
func TestTokenOnlyFromCookieAndPassedOn(t *testing.T) {
	cases := []struct {
		name       string
		cookie     string
		header     string
		wantStatus int
	}{
		{"standard token in cookie", support.StandardToken, "", http.StatusOK},
		{"standard token only in Authorization header", "", support.StandardToken, http.StatusUnauthorized},
		{"cookie with tampered signature", tokentest.Tamper(support.StandardToken), "", http.StatusUnauthorized},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: the gateway knows K1
			s := support.NewGateway(t)
			r := support.Request(http.MethodGet, examplePath, tc.cookie, nil)
			if tc.header != "" {
				r.Header.Set("Authorization", "Bearer "+tc.header)
			}

			// when
			w := s.Do(r)

			// then
			if w.Code != tc.wantStatus {
				t.Fatalf("status %d, want %d", w.Code, tc.wantStatus)
			}
			got := s.Service.Requests()
			if tc.wantStatus == http.StatusOK {
				if len(got) != 1 || got[0].Cookie != support.StandardToken {
					t.Fatalf("service got %+v, want one request with the standard token", got)
				}
			} else if len(got) != 0 {
				t.Fatal("service was reached")
			}
		})
	}
}

// An expired token is renewed within the idle timeout; the service sees only the new one.
func TestRenewsExpiredTokenWithinIdleTimeout(t *testing.T) {
	expired := func(d time.Duration) string {
		return tokentest.Sign(tokentest.K1, tokentest.Standard().ExpiredFor(d))
	}
	cases := []struct {
		name          string
		token         string
		projectURL    string
		idle          time.Duration
		refreshStatus int
		authDown      bool
		wantStatus    int
		wantRenewed   bool
		wantNoAuth    bool
	}{
		{"expired 1 s", expired(time.Second), "", 0, http.StatusOK, false, http.StatusOK, true, false},
		{"expired 1 s, https", expired(time.Second), "https://app.example", 0, http.StatusOK, false, http.StatusOK, true, false},
		{"expired exactly 60 min", expired(60 * time.Minute), "", 0, http.StatusOK, false, http.StatusOK, true, false},
		{"expired 60 min + 1 s", expired(60*time.Minute + time.Second), "", 0, http.StatusOK, false, http.StatusUnauthorized, false, true},
		{"idle 5 min, expired 5 min + 1 s", expired(5*time.Minute + time.Second), "", 5 * time.Minute, http.StatusOK, false, http.StatusUnauthorized, false, true},
		{"auth rejects renewal", expired(time.Second), "", 0, http.StatusUnauthorized, false, http.StatusUnauthorized, false, false},
		{"auth unreachable", expired(time.Second), "", 0, http.StatusOK, true, http.StatusServiceUnavailable, false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: the gateway knows K1, idle timeout 60 min, project http://localhost:8080; the fake renews to T2
			s := renewalGateway(t, tc.projectURL, tc.idle, tc.refreshStatus, tc.authDown)

			// when
			w := s.Do(support.Request(http.MethodGet, examplePath, tc.token, nil))

			// then
			if w.Code != tc.wantStatus {
				t.Fatalf("status %d, want %d", w.Code, tc.wantStatus)
			}
			if tc.wantNoAuth && len(s.Auth.Requests()) != 0 {
				t.Fatal("auth service was asked")
			}
			got := s.Service.Requests()
			if !tc.wantRenewed {
				if len(got) != 0 {
					t.Fatal("service was reached")
				}
				return
			}
			checkRenewed(t, w, got, tc.token, tc.projectURL)
		})
	}
}

// renewalGateway is the gateway of TestRenewsExpiredTokenWithinIdleTimeout: project address and idle timeout of the
// case (empty or 0: the defaults), the answer of the fake to a renewal, the auth service down or not.
func renewalGateway(t *testing.T, projectURL string, idle time.Duration, refreshStatus int, authDown bool) *support.Setup {
	t.Helper()
	s := support.NewGateway(t, support.WithConfig(func(c *gateway.Config) {
		if projectURL != "" {
			c.ProjectURL, _ = url.Parse(projectURL)
		}
		if idle != 0 {
			c.IdleTimeout = idle
		}
	}))
	s.Auth.RefreshStatus = refreshStatus
	if authDown {
		s.Auth.Server.Close()
	}
	return s
}

// checkRenewed: the answer carries T2 in the cookie (HttpOnly, SameSite=Lax, Secure on https, lasting until T2's
// expiry plus 60 min), the service got exactly one request with T2 and the old token in no header.
func checkRenewed(t *testing.T, w *httptest.ResponseRecorder, got []support.Recorded, oldToken, projectURL string) {
	t.Helper()
	c := support.TokenCookie(w)
	if c == nil || c.Value != support.T2 || !c.HttpOnly || c.SameSite != http.SameSiteLaxMode {
		t.Fatalf("cookie %+v, want T2, HttpOnly, SameSite=Lax", c)
	}
	if c.Secure != strings.HasPrefix(projectURL, "https:") {
		t.Fatalf("cookie Secure = %v", c.Secure)
	}
	if minEnd := support.T2Exp.Add(60 * time.Minute); c.Expires.Before(minEnd) && c.MaxAge < int(minEnd.Sub(tokentest.Now).Seconds()) {
		t.Fatalf("cookie ends %v / max-age %d, want at least %v", c.Expires, c.MaxAge, minEnd)
	}
	if len(got) != 1 || got[0].Cookie != support.T2 {
		t.Fatalf("service got %+v, want T2", got)
	}
	for name, values := range got[0].Header {
		if strings.Contains(strings.Join(values, " "), oldToken) {
			t.Fatalf("old token reached the service in header %s", name)
		}
	}
}

// Without any key the gateway answers 503; with known keys it keeps checking while the auth service is down.
func TestKeysWhileAuthServiceIsDown(t *testing.T) {
	cases := []struct {
		name        string
		loadKeys    bool
		path        string
		token       string
		wantStatus  int
		wantService bool
	}{
		{"knows K1, auth down", true, examplePath, support.StandardToken, http.StatusOK, true},
		{"never fetched a key, auth down", false, examplePath, support.StandardToken, http.StatusServiceUnavailable, false},
		{"never fetched a key, health", false, "/healthz", "", http.StatusOK, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: the gateway in the state of the case; the auth service is unreachable
			var opts []support.Option
			if !tc.loadKeys {
				opts = append(opts, support.WithoutKeys())
			}
			s := support.NewGateway(t, opts...)
			s.Auth.Server.Close()

			// when
			w := s.Do(support.Request(http.MethodGet, tc.path, tc.token, nil))

			// then
			if w.Code != tc.wantStatus {
				t.Fatalf("status %d, want %d", w.Code, tc.wantStatus)
			}
			if got := len(s.Service.Requests()) == 1; got != tc.wantService {
				t.Fatalf("service reached = %v, want %v", got, tc.wantService)
			}
		})
	}
}

// A request with a valid token never reaches the auth service.
func TestValidTokenNeverAsksAuthService(t *testing.T) {
	// given: the gateway knows K1; the fake auth service is reachable and counts
	s := support.NewGateway(t)

	// when
	s.Do(support.Request(http.MethodGet, examplePath, support.StandardToken, nil))

	// then
	if len(s.Service.Requests()) != 1 {
		t.Fatal("service not reached")
	}
	if n := len(s.Auth.Requests()); n != 0 {
		t.Fatalf("auth service got %d requests, want 0", n)
	}
}

// State-changing requests only from the project address.
func TestOriginCheckForStateChangingRequests(t *testing.T) {
	cases := []struct {
		name       string
		method     string
		path       string
		origin     string // "-": no Origin header
		wantStatus int    // 0: reaches the target
	}{
		{"POST own origin", http.MethodPost, examplePath, "https://app.example", 0},
		{"POST foreign", http.MethodPost, examplePath, "https://fremd.example", http.StatusForbidden},
		{"PUT foreign", http.MethodPut, examplePath, "https://fremd.example", http.StatusForbidden},
		{"PATCH foreign", http.MethodPatch, examplePath, "https://fremd.example", http.StatusForbidden},
		{"DELETE foreign", http.MethodDelete, examplePath, "https://fremd.example", http.StatusForbidden},
		{"POST without origin", http.MethodPost, examplePath, "-", http.StatusForbidden},
		{"POST other scheme", http.MethodPost, examplePath, "http://app.example", http.StatusForbidden},
		{"GET foreign", http.MethodGet, examplePath, "https://fremd.example", 0},
		{"login foreign", http.MethodPost, loginPath, "https://fremd.example", http.StatusForbidden},
		{"refresh foreign", http.MethodPost, "/auth/refresh", "https://fremd.example", http.StatusForbidden},
		{"logout foreign", http.MethodPost, "/auth/logout", "https://fremd.example", http.StatusForbidden},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: project address https://app.example; both fakes; the standard token in the cookie
			s := support.NewGateway(t, support.WithConfig(func(c *gateway.Config) {
				c.ProjectURL, _ = url.Parse("https://app.example")
			}))
			r := support.Request(tc.method, tc.path, support.StandardToken, nil)
			if tc.origin == "-" {
				r.Header.Del("Origin")
			} else {
				r.Header.Set("Origin", tc.origin)
			}

			// when
			w := s.Do(r)

			// then
			if tc.wantStatus == 0 {
				if !reachedAny(s) {
					t.Fatalf("target not reached (status %d)", w.Code)
				}
				return
			}
			if w.Code != tc.wantStatus {
				t.Fatalf("status %d, want %d", w.Code, tc.wantStatus)
			}
			if reachedAny(s) {
				t.Fatal("a fake was reached")
			}
		})
	}
}

// The gateway does not start without the project address; the message names the variable.
func TestDoesNotStartWithoutProjectURL(t *testing.T) {
	cases := []struct {
		name       string
		projectURL string
		wantStart  bool
	}{
		{"set", "http://localhost:8080", true},
		{"missing", "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: the settings of the gateway
			env := map[string]string{"PROJECT_URL": tc.projectURL}

			// when
			_, err := gateway.LoadConfig(func(k string) string { return env[k] })

			// then
			if tc.wantStart && err != nil {
				t.Fatalf("does not start: %v", err)
			}
			if !tc.wantStart && (err == nil || !strings.Contains(err.Error(), "PROJECT_URL")) {
				t.Fatalf("error %v, want one naming PROJECT_URL", err)
			}
		})
	}
}

// hiddenLength hides the length of a body (sent in chunks).
type hiddenLength struct{ io.Reader }

// A body over the limit is answered with 413.
func TestBodyLimit(t *testing.T) {
	cases := []struct {
		name       string
		limit      int64
		size       int
		chunked    bool
		wantStatus int // 0: reaches the service with the full body
	}{
		{"default, exactly 1 MiB", 0, 1 << 20, false, 0},
		{"default, 1 MiB + 1", 0, 1<<20 + 1, false, http.StatusRequestEntityTooLarge},
		{"default, 1 MiB + 1 chunked", 0, 1<<20 + 1, true, http.StatusRequestEntityTooLarge},
		{"1 KiB, 1025 bytes", 1024, 1025, false, http.StatusRequestEntityTooLarge},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: the limit of the case; the standard token; origin = project address
			s := support.NewGateway(t, support.WithConfig(func(c *gateway.Config) {
				if tc.limit != 0 {
					c.MaxBodyBytes = tc.limit
				}
			}))
			var body io.Reader = bytes.NewReader(bytes.Repeat([]byte("a"), tc.size))
			if tc.chunked {
				body = hiddenLength{body}
			}

			// when
			w := s.Do(support.Request(http.MethodPost, examplePath, support.StandardToken, body))

			// then
			got := s.Service.Requests()
			if tc.wantStatus == 0 {
				if len(got) != 1 || len(got[0].Body) != tc.size {
					t.Fatalf("service did not get the full body (status %d)", w.Code)
				}
				return
			}
			if w.Code != tc.wantStatus {
				t.Fatalf("status %d, want %d", w.Code, tc.wantStatus)
			}
			for _, r := range got {
				if len(r.Body) == tc.size {
					t.Fatal("service got the full body")
				}
			}
		})
	}
}

// The gateway passes the client address on to the auth service.
func TestPassesClientAddressToAuthService(t *testing.T) {
	cases := []struct {
		name      string
		proxies   []string
		sender    string
		forwarded string
		want      string
	}{
		{"sender, no header", []string{"10.0.0.2"}, "203.0.113.5", "", "203.0.113.5"},
		{"client sets header", []string{"10.0.0.2"}, "203.0.113.5", "198.51.100.7", "203.0.113.5"},
		{"from proxy", []string{"10.0.0.2"}, "10.0.0.2", "198.51.100.7", "198.51.100.7"},
		{"from proxy, two addresses", []string{"10.0.0.2"}, "10.0.0.2", "192.0.2.1, 198.51.100.7", "198.51.100.7"},
		{"no proxy registered", nil, "10.0.0.2", "198.51.100.7", "10.0.0.2"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: the registered proxies; the fake auth service
			s := support.NewGateway(t, support.WithConfig(func(c *gateway.Config) { c.TrustedProxies = tc.proxies }))
			r := support.Request(http.MethodPost, loginPath, "", support.JSONBody(map[string]string{"name": "anna", "password": tokentest.Anna.Secret}))
			r.RemoteAddr = tc.sender + ":40000"
			if tc.forwarded != "" {
				r.Header.Set("X-Forwarded-For", tc.forwarded)
			}

			// when
			s.Do(r)

			// then
			got := s.Auth.Requests()
			if len(got) != 1 {
				t.Fatalf("auth service got %d requests", len(got))
			}
			parts := strings.Split(got[0].Header.Get("X-Forwarded-For"), ",")
			if addr := strings.TrimSpace(parts[len(parts)-1]); addr != tc.want {
				t.Fatalf("client address %q, want %q", addr, tc.want)
			}
		})
	}
}

// Neither password nor token leaks into logs, response bodies or headers other than the token cookie.
func TestNoPasswordOrTokenLeaks(t *testing.T) {
	secrets := []string{tokentest.Anna.Secret, support.StandardToken, support.T2}
	cases := []struct {
		name  string
		build func() *http.Request
	}{
		{"login with password", func() *http.Request {
			return support.Request(http.MethodPost, loginPath, "", support.JSONBody(map[string]string{"name": "anna", "password": tokentest.Anna.Secret}))
		}},
		{"standard token in cookie", func() *http.Request {
			return support.Request(http.MethodGet, examplePath, support.StandardToken, nil)
		}},
		{"token only in header (401)", func() *http.Request {
			r := support.Request(http.MethodGet, examplePath, "", nil)
			r.Header.Set("Authorization", "Bearer "+support.StandardToken)
			return r
		}},
		{"expired 1 s, renewed to T2", func() *http.Request {
			return support.Request(http.MethodGet, examplePath, tokentest.Sign(tokentest.K1, tokentest.Standard().ExpiredFor(time.Second)), nil)
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given: the log of the gateway is captured; the fake renews to T2
			s := support.NewGateway(t)

			// when
			w := s.Do(tc.build())

			// then
			headers := w.Header().Clone()
			headers.Del("Set-Cookie")
			var exposed strings.Builder
			exposed.WriteString(s.Logs.String())
			exposed.WriteString(w.Body.String())
			for name, values := range headers {
				exposed.WriteString(name + ": " + strings.Join(values, " "))
			}
			for _, c := range w.Result().Cookies() {
				if c.Name != "access_token" {
					exposed.WriteString(c.String())
				}
			}
			for _, secret := range secrets {
				if strings.Contains(exposed.String(), secret) {
					t.Fatalf("leaked %q", secret[:8])
				}
			}
		})
	}
}

// Under concurrent load the gateway keeps its connections to the service open.
func TestKeepsConnectionsOpenUnderLoad(t *testing.T) {
	const requests, concurrent = 500, 50
	// given: the gateway with a fake service that counts new connections; the standard token
	var newConnections atomic.Int64
	service := httptest.NewUnstartedServer(&support.ServiceFake{})
	service.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateNew {
			newConnections.Add(1)
		}
	}
	service.Start()
	t.Cleanup(service.Close)
	s := support.NewGateway(t, support.WithConfig(func(c *gateway.Config) {
		c.Upstreams[gateway.UpstreamExample], _ = url.Parse(service.URL)
	}))
	var answered [requests]int

	// when: 500 requests to a route of the service, in waves of 50 at the same time
	for wave := 0; wave < requests; wave += concurrent {
		var wg sync.WaitGroup
		for i := wave; i < wave+concurrent; i++ {
			wg.Go(func() {
				answered[i] = s.Do(support.Request(http.MethodGet, examplePath, support.StandardToken, nil)).Code
			})
		}
		wg.Wait()
	}

	// then
	for i, code := range answered {
		if code != http.StatusOK {
			t.Fatalf("request %d: status %d, want 200", i+1, code)
		}
	}
	if n := newConnections.Load(); n > concurrent {
		t.Fatalf("the service saw %d new connections, want at most %d", n, concurrent)
	}
}
