package tokencheck

// IdentityBody is the answer body with an identity, as the auth service and every service return it.
type IdentityBody struct {
	UserID string `json:"user_id"`
	Name   string `json:"name"`
	Role   Role   `json:"role"`
}

// Body is the identity as answer body.
func (id Identity) Body() IdentityBody {
	return IdentityBody{UserID: id.UserID, Name: id.Name, Role: id.Role}
}
