package users

import (
	"context"
	"slices"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/ingogascher/go-service-kit/database"
	"github.com/ingogascher/go-service-kit/tokencheck"
)

// User is a stored user.
type User struct {
	ID           string
	Name         string
	Role         tokencheck.Role
	Active       bool
	PasswordHash string
	// MustChangePassword: the password is a start password, one the person did not choose.
	MustChangePassword   bool
	CreatedAt, UpdatedAt time.Time
}

// userRow is the table class of the users.
type userRow struct {
	ID                 string `gorm:"primaryKey"`
	Name               string
	NameKey            string // the name in lower case, unique
	Role               string
	Active             bool
	PasswordHash       string
	MustChangePassword bool
	CreatedAt          time.Time
	UpdatedAt          time.Time
}

// TableName names the table.
func (userRow) TableName() string { return "users" }

// nameKey is the form of a name that is unique: names differ in more than case.
func nameKey(name string) string { return strings.ToLower(name) }

// UserRepository reads and writes the users, in the transaction it is created on.
type UserRepository struct {
	database.Repository[User, userRow, string]
	db *gorm.DB
}

// NewUserRepository is the repository of the users on the database or the transaction db.
func NewUserRepository(db *gorm.DB) UserRepository {
	base := database.NewRepository[User, userRow, string](db, func(u User) userRow {
		return userRow{ID: u.ID, Name: u.Name, NameKey: nameKey(u.Name), Role: string(u.Role), Active: u.Active, PasswordHash: u.PasswordHash,
			MustChangePassword: u.MustChangePassword, CreatedAt: u.CreatedAt, UpdatedAt: u.UpdatedAt}
	}, func(r userRow) User {
		return User{ID: r.ID, Name: r.Name, Role: tokencheck.Role(r.Role), Active: r.Active, PasswordHash: r.PasswordHash,
			MustChangePassword: r.MustChangePassword, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt}
	})
	return UserRepository{Repository: base, db: db}
}

// ByName is the user with the name regardless of case.
func (r UserRepository) ByName(ctx context.Context, name string) (User, bool, error) {
	return r.ByValues(ctx, map[string]any{"name_key": nameKey(name)})
}

// Count is the number of users.
func (r UserRepository) Count(ctx context.Context) (int, error) {
	var n int64
	err := r.db.WithContext(ctx).Model(&userRow{}).Count(&n).Error
	return int(n), err
}

// AllByName are all users in the order of their names, without their password hashes.
func (r UserRepository) AllByName(ctx context.Context) ([]User, error) {
	return r.List(r.db.WithContext(ctx).Omit("password_hash").Order(clause.OrderByColumn{Column: clause.Column{Name: "name_key"}}))
}

// matchingPart is how many values a query of Matching names at most: PostgreSQL takes 65535 parameters, SQLite 32766.
const matchingPart = 10_000

// Matching are the users with one of the IDs or, regardless of case, one of the names, locked until the transaction ends
// in the order of their IDs.
func (r UserRepository) Matching(ctx context.Context, ids, names []string) ([]User, error) {
	keys := make([]string, len(names))
	for i, name := range names {
		keys[i] = nameKey(name)
	}
	all := slices.Clone(ids)
	for part := range slices.Chunk(keys, matchingPart) {
		var named []string
		if err := r.db.WithContext(ctx).Model(&userRow{}).Where(map[string]any{"name_key": part}).Pluck("id", &named).Error; err != nil {
			return nil, err
		}
		all = append(all, named...)
	}
	slices.Sort(all)
	var found []User
	for part := range slices.Chunk(slices.Compact(all), matchingPart) {
		locked, err := r.List(r.db.WithContext(ctx).Clauses(clause.Locking{Strength: clause.LockingStrengthUpdate}).
			Where(map[string]any{"id": part}).Order(clause.OrderByColumn{Column: clause.PrimaryColumn}))
		if err != nil {
			return nil, err
		}
		found = append(found, locked...)
	}
	return found, nil
}

// LockActiveAdmins are the active admins, locked until the transaction ends in the order of their IDs, so changes at the
// same time wait for each other.
func (r UserRepository) LockActiveAdmins(ctx context.Context) ([]User, error) {
	return r.List(r.db.WithContext(ctx).Clauses(clause.Locking{Strength: clause.LockingStrengthUpdate}).
		Where(map[string]any{"role": string(tokencheck.RoleAdmin), "active": true}).
		Order(clause.OrderByColumn{Column: clause.PrimaryColumn}))
}

// OtherActiveAdmins is the number of active admins besides the user with the ID.
func (r UserRepository) OtherActiveAdmins(ctx context.Context, id string) (int, error) {
	var n int64
	err := r.db.WithContext(ctx).Model(&userRow{}).Where(map[string]any{"role": string(tokencheck.RoleAdmin), "active": true}).
		Not(map[string]any{"id": id}).Count(&n).Error
	return int(n), err
}

// LockByID is the user, locked until the transaction ends; false if there is none.
func (r UserRepository) LockByID(ctx context.Context, id string) (User, bool, error) {
	return r.One(r.db.WithContext(ctx).Clauses(clause.Locking{Strength: clause.LockingStrengthUpdate}).
		Where(clause.Eq{Column: clause.PrimaryColumn, Value: id}))
}

// RolesOutside are the roles of users that are not in the set, in alphabetical order.
func (r UserRepository) RolesOutside(ctx context.Context, set []tokencheck.Role) ([]string, error) {
	names := make([]string, len(set))
	for i, role := range set {
		names[i] = string(role)
	}
	var roles []string
	err := r.db.WithContext(ctx).Model(&userRow{}).Not(map[string]any{"role": names}).Distinct().
		Order(clause.OrderByColumn{Column: clause.Column{Name: "role"}}).Pluck("role", &roles).Error
	return roles, err
}
