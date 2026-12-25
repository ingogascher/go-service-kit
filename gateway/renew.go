package gateway

import (
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/ingogascher/go-service-kit/jsonhttp"
	"github.com/ingogascher/go-service-kit/observability"
	"github.com/ingogascher/go-service-kit/tokencheck"
)

// errAuthUnavailable: the auth service did not answer the renewal (unreachable, 5xx or an answer without token).
var errAuthUnavailable = errors.New("auth service unavailable")

// renew asks the auth service for a new token, sets the cookie and returns the new token with its identity. A refusal
// is 401, an unavailable auth service 503 (the request cannot be decided).
func (g *Gateway) renew(w http.ResponseWriter, r *http.Request, old string) (string, tokencheck.Identity, bool) {
	token, err := g.refreshAtAuth(r, old)
	if err != nil {
		if errors.Is(err, errAuthUnavailable) {
			observability.Error(r.Context(), g.logger, "token renewal failed", err, "event.name", "gateway.renewal_failed")
			jsonhttp.Error(w, http.StatusServiceUnavailable, "auth_unavailable")
			return "", tokencheck.Identity{}, false
		}
		jsonhttp.Error(w, http.StatusUnauthorized, "unauthorized")
		return "", tokencheck.Identity{}, false
	}
	id, err := g.verifier.Verify(r.Context(), token)
	if err != nil {
		jsonhttp.Error(w, http.StatusUnauthorized, "unauthorized")
		return "", tokencheck.Identity{}, false
	}
	g.cookies.Set(w.Header(), token, id.ExpiresAt)
	return token, id, true
}

// refreshAtAuth calls the refresh route of the auth service with the old token and the client address.
func (g *Gateway) refreshAtAuth(r *http.Request, old string) (string, error) {
	target := g.cfg.Upstreams[UpstreamAuth].JoinPath(refreshPath)
	req, err := http.NewRequestWithContext(r.Context(), http.MethodPost, target.String(), nil)
	if err != nil {
		return "", err
	}
	tokencheck.SetBearer(req, old)
	req.Header.Set("X-Forwarded-For", g.clients.ClientAddress(r))
	resp, err := g.client.Do(req)
	if err != nil {
		return "", fmt.Errorf("%w: %w", errAuthUnavailable, err)
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxTokenAnswer)) // keeps the connection
		_ = resp.Body.Close()
	}()
	switch {
	case resp.StatusCode >= 500:
		return "", fmt.Errorf("%w: status %d", errAuthUnavailable, resp.StatusCode)
	case resp.StatusCode != http.StatusOK:
		return "", fmt.Errorf("refused: status %d", resp.StatusCode)
	}
	answer, err := readTokenBody(resp.Body)
	if err != nil {
		return "", fmt.Errorf("%w: %w", errAuthUnavailable, err)
	}
	return answer.AccessToken, nil
}
