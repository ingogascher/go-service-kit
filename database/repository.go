package database

import (
	"context"

	"gorm.io/gorm"
)

// Repository has the common commands of the repository of one entity, which embeds it: Entity is the data object it hands
// out, Row the table class only the repository knows, Key the type of the primary key. It starts no transaction: created
// on the connection of one, it works in that one.
type Repository[Entity, Row any, Key comparable] struct {
	db       *gorm.DB
	toRow    func(Entity) Row
	toEntity func(Row) Entity
}

// NewRepository is the base of a repository on the database or the transaction db.
func NewRepository[Entity, Row any, Key comparable](db *gorm.DB, toRow func(Entity) Row, toEntity func(Row) Entity) Repository[Entity, Row, Key] {
	return Repository[Entity, Row, Key]{db: db, toRow: toRow, toEntity: toEntity}
}

// ByKey is the entity with the key; false if there is none.
func (r Repository[Entity, Row, Key]) ByKey(_ context.Context, _ Key) (Entity, bool, error) {
	var none Entity
	return none, false, errNotImplemented
}

// ByValues is the entity whose columns have the values; false if there is none, an error if there are several.
func (r Repository[Entity, Row, Key]) ByValues(_ context.Context, _ map[string]any) (Entity, bool, error) {
	var none Entity
	return none, false, errNotImplemented
}

// All are all entities in the order of their keys.
func (r Repository[Entity, Row, Key]) All(_ context.Context) ([]Entity, error) {
	return nil, errNotImplemented
}

// Save stores the entity: a new one, or in place of the one with its key.
func (r Repository[Entity, Row, Key]) Save(_ context.Context, _ Entity) error {
	return errNotImplemented
}

// Delete removes the entity with the key and tells whether there was one.
func (r Repository[Entity, Row, Key]) Delete(_ context.Context, _ Key) (bool, error) {
	return false, errNotImplemented
}
