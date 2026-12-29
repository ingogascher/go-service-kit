package auth

import (
	"context"
	"errors"
	"io"

	"github.com/ingogascher/go-service-kit/database"
)

// WriteSchema writes the data model of the auth service after the migrations of the module and the project's own as
// JSON, for the overview (command schema). It needs no database of its own.
func WriteSchema(_ context.Context, _ io.Writer, _ []database.Migration) error {
	return errors.New("not implemented")
}
