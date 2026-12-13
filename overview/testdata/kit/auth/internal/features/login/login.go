// Package login signs a user in.
package login

import "net/http"

// Handler answers the sign-in.
func Handler() http.Handler { return http.NotFoundHandler() }
