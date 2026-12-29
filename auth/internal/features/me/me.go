// Package me answers who is signed in, from the verified token of a session that is still open.
package me

import (
	"net/http"

	"github.com/ingogascher/go-service-kit/jsonhttp"
	"github.com/ingogascher/go-service-kit/tokencheck"
)

// Handler answers GET /auth/me (behind tokencheck.RequireRoles and signedin.Check).
func Handler(w http.ResponseWriter, r *http.Request) {
	id, _ := tokencheck.IdentityFrom(r.Context())
	jsonhttp.Write(w, http.StatusOK, id.Body())
}
