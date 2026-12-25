package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/ingogascher/go-service-kit/tokencheck"
)

// The session routes of the auth service (all POST): the gateway makes the token cookie out of their answers.
const (
	loginPath   = "/auth/login"
	refreshPath = "/auth/refresh"
	logoutPath  = "/auth/logout"
)

// maxTokenAnswer limits the answer to a login or renewal the gateway reads.
const maxTokenAnswer = 64 << 10

// errNoToken: a successful login or renewal of the auth service without token or expiry. It carries nothing of the answer.
var errNoToken = errors.New("answer of the auth service without token or expiry")

// sessionPath is the session route the request goes to ("" none), told by the path as the auth service gets it, so it
// also holds for a subtree or prefix route.
func sessionPath(route Route, r *http.Request) string {
	if route.Upstream != UpstreamAuth || r.Method != http.MethodPost {
		return ""
	}
	switch r.URL.Path {
	case loginPath, refreshPath, logoutPath:
		return r.URL.Path
	}
	return ""
}

// sessionPathKey keeps the session route in the context of a forwarded request.
type sessionPathKey struct{}

func withSessionPath(r *http.Request, path string) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), sessionPathKey{}, path))
}

// serviceAnswered works on the answer of a service before it goes to the client: the token cookie of a session route,
// the end of an event stream.
func (g *Gateway) serviceAnswered(res *http.Response) error {
	path, _ := res.Request.Context().Value(sessionPathKey{}).(string)
	succeeded := res.StatusCode >= 200 && res.StatusCode < 300
	switch {
	case path == refreshPath && res.StatusCode == http.StatusUnauthorized, path == logoutPath && succeeded:
		g.cookies.clear(res.Header)
	case path != "" && succeeded:
		if err := g.tokenIntoCookie(res); err != nil {
			return err
		}
	}
	return endEventStreamOnStop(res)
}

// tokenIntoCookie moves the token of a login or renewal from the body into the token cookie; the browser gets only the
// identity.
func (g *Gateway) tokenIntoCookie(res *http.Response) error {
	answer, err := readTokenBody(res.Body)
	if err != nil {
		return err
	}
	_ = res.Body.Close()
	body, err := json.Marshal(answer.IdentityBody)
	if err != nil {
		return err
	}
	res.Body, res.ContentLength = io.NopCloser(bytes.NewReader(body)), int64(len(body))
	res.Header.Set("Content-Length", strconv.Itoa(len(body)))
	g.cookies.set(res.Header, answer.AccessToken, g.cfg.Now().Add(time.Duration(answer.ExpiresIn)*time.Second))
	return nil
}

// readTokenBody reads the answer of the auth service to a login or renewal; errNoToken without token or expiry.
func readTokenBody(body io.Reader) (tokencheck.TokenBody, error) {
	raw, err := io.ReadAll(io.LimitReader(body, maxTokenAnswer))
	if err != nil {
		return tokencheck.TokenBody{}, fmt.Errorf("answer of the auth service: %w", err)
	}
	var answer tokencheck.TokenBody
	if json.Unmarshal(raw, &answer) != nil || answer.AccessToken == "" || answer.ExpiresIn <= 0 {
		return tokencheck.TokenBody{}, errNoToken
	}
	return answer, nil
}
