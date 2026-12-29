package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/ingogascher/go-service-kit/auth/internal/shared/migrations"
	"github.com/ingogascher/go-service-kit/database"
)

// WriteSchema writes the data model of the auth service after the migrations of the module and the project's own as
// JSON, for the overview (command schema). The migrations run in a temporary SQLite file, no database is needed.
func WriteSchema(ctx context.Context, out io.Writer, own []database.Migration) (err error) {
	dir, err := os.MkdirTemp("", "auth-schema-*")
	if err != nil {
		return fmt.Errorf("schema: %w", err)
	}
	defer func() { err = errors.Join(err, os.RemoveAll(dir)) }()
	db, err := database.Open(ctx, "sqlite:"+filepath.Join(dir, "schema.db"))
	if err != nil {
		return fmt.Errorf("schema: %w", err)
	}
	defer func() { err = errors.Join(err, database.Close(db)) }()
	if err := database.Migrate(ctx, db, migrations.Kit(), migrations.Project(own)); err != nil {
		return fmt.Errorf("schema: %w", err)
	}
	schema, err := database.ReadSchema(ctx, db)
	if err != nil {
		return fmt.Errorf("schema: %w", err)
	}
	return json.NewEncoder(out).Encode(schema)
}
