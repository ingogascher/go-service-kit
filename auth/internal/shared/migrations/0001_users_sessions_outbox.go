package migrations

import (
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/ingogascher/go-service-kit/messaging"
)

// user0001 are the users with one role each. NameKey is the name in lower case: names are unique regardless of case.
type user0001 struct {
	ID                 string    `gorm:"primaryKey"`
	Name               string    `gorm:"not null"`
	NameKey            string    `gorm:"not null;uniqueIndex:users_name_key_unique"`
	Role               string    `gorm:"not null"`
	Active             bool      `gorm:"not null"`
	PasswordHash       string    `gorm:"not null"`
	MustChangePassword bool      `gorm:"not null"`
	CreatedAt          time.Time `gorm:"not null"`
	UpdatedAt          time.Time `gorm:"not null"`
}

func (user0001) TableName() string { return "users" }

// session0001 are the sign-ins of the users; ended_at is read by the backup of a project, too.
type session0001 struct {
	ID        string    `gorm:"primaryKey"`
	UserID    string    `gorm:"not null;index:sessions_user_id"`
	User      *user0001 `gorm:"foreignKey:UserID"`
	CreatedAt time.Time `gorm:"not null"`
	EndedAt   *time.Time
}

func (session0001) TableName() string { return "sessions" }

// usersSessionsOutbox creates the tables of the auth service. In a database of v0.14.0 to v0.15.1 they are there, with
// the column types of that time, which stay: it only adds the name in lower case.
func usersSessionsOutbox(tx *gorm.DB) error {
	if tx.Migrator().HasTable(&user0001{}) {
		return addNameKey(tx)
	}
	if err := tx.Migrator().CreateTable(&user0001{}, &session0001{}); err != nil {
		return err
	}
	return messaging.CreateOutboxTable(tx)
}

// addNameKey adds the name in lower case in three steps: empty, filled, then required and unique.
func addNameKey(tx *gorm.DB) error {
	type user struct {
		ID, Name string
		NameKey  *string
	}
	users := tx.Table("users")
	if err := users.Migrator().AddColumn(&user{}, "NameKey"); err != nil {
		return err
	}
	var stored []user
	if err := tx.Table("users").Select("id", "name").Find(&stored).Error; err != nil {
		return err
	}
	for _, u := range stored {
		if err := tx.Table("users").Where(map[string]any{"id": u.ID}).UpdateColumn("name_key", strings.ToLower(u.Name)).Error; err != nil {
			return err
		}
	}
	if err := tx.Migrator().AlterColumn(&user0001{}, "NameKey"); err != nil {
		return err
	}
	return tx.Migrator().CreateIndex(&user0001{}, "users_name_key_unique")
}
