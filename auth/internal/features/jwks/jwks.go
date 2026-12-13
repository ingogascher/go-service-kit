// Package jwks publishes the public keys of the service (current and, after a change, previous) as JWKS.
package jwks

import (
	"crypto/ed25519"
	"net/http"

	"github.com/ingogascher/go-service-kit/tokencheck"
)

// Handler answers GET /.well-known/jwks.json.
func Handler(keys map[string]ed25519.PublicKey) http.HandlerFunc {
	body := tokencheck.JWKS(keys)
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "max-age=60")
		_, _ = w.Write(body)
	}
}
