package support

import (
	"context"
	"embed"
	"errors"
	"io/fs"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ingogascher/go-service-kit/auth"
	"github.com/ingogascher/go-service-kit/auth/internal/shared/db"
	"github.com/ingogascher/go-service-kit/tokencheck"
)

// RoleEditor is the own role of the test project.
const RoleEditor tokencheck.Role = "editor"

//go:embed testprojekt/*.sql
var testProjectFiles embed.FS

// TestProjectMigrations are the migrations of the test project (its tables for the claim tenant and the hook calls).
func TestProjectMigrations() fs.FS {
	files, _ := fs.Sub(testProjectFiles, "testprojekt") // a fixed directory of the embedded files
	return files
}

// TestProject are the extensions of the standard test data "Test-Projekt" (012): role set admin, user, editor; own
// password rule "contains a digit" (reason needs_digit); own claim tenant from its table; a hook that writes every call
// into its table. A test takes the parts it uses (WithOptions).
func TestProject() auth.Options {
	return auth.Options{
		Roles:        []tokencheck.Role{tokencheck.RoleAdmin, tokencheck.RoleUser, RoleEditor},
		PasswordRule: NeedsDigit,
		Claims:       auth.Claims{Names: []string{"tenant"}, Values: TenantOf},
		OnUserChange: RecordHookCall,
		Migrations:   TestProjectMigrations(),
	}
}

// NeedsDigit is the password rule of the test project: a password contains a digit.
func NeedsDigit(_, password string) string {
	if strings.ContainsAny(password, "0123456789") {
		return ""
	}
	return "needs_digit"
}

// TenantOf delivers the claim tenant of the user from the table of the test project (none: no value).
func TenantOf(ctx context.Context, d auth.DB, userID string) (map[string]any, error) {
	var tenant string
	err := d.QueryRow(ctx, "SELECT tenant FROM testprojekt_tenants WHERE user_id = $1", userID).Scan(&tenant)
	if errors.Is(err, pgx.ErrNoRows) {
		return map[string]any{}, nil
	}
	if err != nil {
		return nil, err
	}
	return map[string]any{"tenant": tenant}, nil
}

// RecordHookCall is the hook of the test project: it writes the call into its table.
func RecordHookCall(ctx context.Context, d auth.DB, c auth.UserChange) error {
	_, err := d.Exec(ctx, "INSERT INTO testprojekt_hook_calls (user_id, kind, role, status) VALUES ($1, $2, $3, $4)",
		c.UserID, c.Kind, string(c.Role), c.Status)
	return err
}

// SetTenant sets the tenant of the user in the table of the test project.
func SetTenant(t *testing.T, pool *pgxpool.Pool, userID, tenant string) {
	t.Helper()
	if _, err := pool.Exec(context.Background(), `INSERT INTO testprojekt_tenants (user_id, tenant) VALUES ($1, $2)
		ON CONFLICT (user_id) DO UPDATE SET tenant = EXCLUDED.tenant`, userID, tenant); err != nil {
		t.Fatalf("given: tenant: %v", err)
	}
}

// HookCall is a call of the hook of the test project.
type HookCall struct {
	UserID, Kind, Role, Status string
}

// HookCalls are the calls of the hook of the test project, in their order.
func HookCalls(t *testing.T, pool *pgxpool.Pool) []HookCall {
	t.Helper()
	rows, err := pool.Query(context.Background(), "SELECT user_id::text, kind, role, status FROM testprojekt_hook_calls ORDER BY position")
	if err != nil {
		t.Fatalf("hook calls: %v", err)
	}
	calls, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (HookCall, error) {
		var c HookCall
		err := r.Scan(&c.UserID, &c.Kind, &c.Role, &c.Status)
		return c, err
	})
	if err != nil {
		t.Fatalf("hook calls: %v", err)
	}
	return calls
}

// MigrateProject applies the module's and then the project's migrations, as the migrate command does.
func MigrateProject(t *testing.T, pool *pgxpool.Pool, project fs.FS) {
	t.Helper()
	if err := db.Run(context.Background(), pool, db.Module(), db.Project(project)); err != nil {
		t.Fatalf("given: migrate: %v", err)
	}
}
