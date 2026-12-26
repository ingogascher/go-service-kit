package messaging

import (
	"context"

	"github.com/ingogascher/go-service-kit/tokencheck"
)

// User is who caused an event: the user ID and the role from the verified token of the request.
type User struct {
	ID   string
	Role tokencheck.Role
}

// UserFrom is the user behind ctx; false if there is none.
func UserFrom(context.Context) (User, bool) {
	return User{ID: "not implemented", Role: "not implemented"}, true
}
