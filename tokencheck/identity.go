package tokencheck

import (
	"math"
	"time"
)

// IdentityBody is the answer body with an identity, as the auth service and every service return it.
type IdentityBody struct {
	UserID string `json:"user_id"`
	Name   string `json:"name"`
	Role   Role   `json:"role"`
	// MustChangePassword: the person has a start password and reaches nothing else at the gateway until it is changed.
	MustChangePassword bool `json:"must_change_password"`
}

// Body is the identity as answer body.
func (id Identity) Body() IdentityBody {
	return IdentityBody{UserID: id.UserID, Name: id.Name, Role: id.Role, MustChangePassword: id.MustChangePassword}
}

// TokenBody is the answer body of the auth service to a login or renewal: the identity, the new token and its remaining
// lifetime in seconds (names as in OAuth 2). It is internal: the gateway puts the token into the cookie and gives the
// browser only the IdentityBody.
type TokenBody struct {
	IdentityBody
	AccessToken string `json:"access_token"`
	ExpiresIn   int64  `json:"expires_in"`
}

// NewTokenBody is the answer with the token that expires at expiresAt.
func NewTokenBody(identity IdentityBody, token string, expiresAt time.Time) TokenBody {
	return TokenBody{IdentityBody: identity, AccessToken: token, ExpiresIn: int64(math.Ceil(time.Until(expiresAt).Seconds()))}
}
