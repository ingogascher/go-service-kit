package support

import (
	"context"
	"strings"
	"testing"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/ingogascher/go-service-kit/auth"
	"github.com/ingogascher/go-service-kit/auth/internal/shared/migrations"
	"github.com/ingogascher/go-service-kit/database"
	"github.com/ingogascher/go-service-kit/tokencheck"
)

// RoleEditor is the own role of the test project.
const RoleEditor tokencheck.Role = "editor"

// tenantRow is the tenant of a user (own claim tenant).
type tenantRow struct {
	UserID string `gorm:"primaryKey"`
	Tenant string `gorm:"not null"`
}

func (tenantRow) TableName() string { return "testprojekt_tenants" }

// hookCallRow is a call of the hook.
type hookCallRow struct {
	Position int64 `gorm:"primaryKey;autoIncrement"`
	HookCall `gorm:"embedded"`
}

func (hookCallRow) TableName() string { return "testprojekt_hook_calls" }

// TestProjectMigrations are the migrations of the test project (its tables for the claim tenant and the hook calls).
func TestProjectMigrations() []database.Migration {
	return []database.Migration{{ID: "0050_testprojekt", Up: func(tx *gorm.DB) error {
		return tx.Migrator().CreateTable(&tenantRow{}, &hookCallRow{})
	}}}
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
	var rows []tenantRow
	if err := d.Where(map[string]any{"user_id": userID}).Find(&rows).Error; err != nil || len(rows) == 0 {
		return map[string]any{}, err
	}
	return map[string]any{"tenant": rows[0].Tenant}, nil
}

// RecordHookCall is the hook of the test project: it writes the call into its table.
func RecordHookCall(ctx context.Context, d auth.DB, c auth.UserChange) error {
	return d.WithContext(ctx).Create(&hookCallRow{HookCall: HookCall{UserID: c.UserID, Kind: c.Kind, Role: string(c.Role), Status: c.Status}}).Error
}

// AddTenant stores the tenant of the user; a second one for the user is an error.
func AddTenant(d auth.DB, userID, tenant string) error {
	return d.Create(&tenantRow{UserID: userID, Tenant: tenant}).Error
}

// SetTenant sets the tenant of the user in the table of the test project.
func SetTenant(t *testing.T, db *Database, userID, tenant string) {
	t.Helper()
	if err := db.Clauses(clause.OnConflict{UpdateAll: true}).Create(&tenantRow{UserID: userID, Tenant: tenant}).Error; err != nil {
		t.Fatalf("given: tenant: %v", err)
	}
}

// HookCall is a call of the hook of the test project.
type HookCall struct {
	UserID, Kind, Role, Status string
}

// HookCalls are the calls of the hook of the test project, in their order.
func HookCalls(t *testing.T, db *Database) []HookCall {
	t.Helper()
	var rows []hookCallRow
	if err := db.Order(clause.OrderByColumn{Column: clause.PrimaryColumn}).Find(&rows).Error; err != nil {
		t.Fatalf("hook calls: %v", err)
	}
	calls := make([]HookCall, len(rows))
	for i, row := range rows {
		calls[i] = row.HookCall
	}
	return calls
}

// MigrateProject applies the module's and then the project's migrations, as the migrate command does.
func MigrateProject(t *testing.T, db *Database, project []database.Migration) {
	t.Helper()
	if err := database.Migrate(context.Background(), db.DB, migrations.Kit(), migrations.Project(project)); err != nil {
		t.Fatalf("given: migrate: %v", err)
	}
}
