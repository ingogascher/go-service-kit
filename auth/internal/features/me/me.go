// Package me answers who is signed in, from the verified token.
package me

import (
	"net/http"

	"github.com/ingogascher/go-service-kit/jsonhttp"
	"github.com/ingogascher/go-service-kit/tokencheck"
)

// Handler answers GET /auth/me (behind tokencheck.RequireRoles).
func Handler(w http.ResponseWriter, r *http.Request) {
	id, _ := tokencheck.IdentityFrom(r.Context())
	jsonhttp.Write(w, http.StatusOK, id.Body())
}
