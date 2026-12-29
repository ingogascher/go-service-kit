package database

import (
	"context"
	"errors"
	"fmt"
	"reflect"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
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
func (r Repository[Entity, Row, Key]) ByKey(ctx context.Context, key Key) (Entity, bool, error) {
	return r.One(r.db.WithContext(ctx).Where(clause.Eq{Column: clause.PrimaryColumn, Value: key}))
}

// ByValues is the entity whose columns have the values; false if there is none, an error if there are several or no
// values are given.
func (r Repository[Entity, Row, Key]) ByValues(ctx context.Context, values map[string]any) (Entity, bool, error) {
	if len(values) == 0 {
		var none Entity
		return none, false, errors.New("database: ByValues without values would match every entry")
	}
	return r.One(r.db.WithContext(ctx).Where(values))
}

// All are all entities in the order of their keys.
func (r Repository[Entity, Row, Key]) All(ctx context.Context) ([]Entity, error) {
	return r.List(r.db.WithContext(ctx).Order(clause.OrderByColumn{Column: clause.PrimaryColumn}))
}

// Save stores the entity: a new one, or in place of the one with its key, every column of it. A key the database assigns
// is left to it while it is zero.
func (r Repository[Entity, Row, Key]) Save(ctx context.Context, entity Entity) error {
	row := r.toRow(entity)
	stmt := &gorm.Statement{DB: r.db}
	if err := stmt.Parse(&row); err != nil {
		return err
	}
	// The values go in by name: saving the row itself, the ORM keeps or sets times and defaults on its own.
	values := map[string]any{}
	var key []clause.Column
	var others []string
	for _, column := range stmt.Schema.DBNames {
		field := stmt.Schema.FieldsByDBName[column]
		value, zero := field.ValueOf(ctx, reflect.ValueOf(&row).Elem())
		if !field.PrimaryKey {
			others = append(others, column)
		} else {
			key = append(key, clause.Column{Name: column})
			if zero && field.AutoIncrement {
				continue
			}
		}
		values[column] = value
	}
	replace := clause.OnConflict{Columns: key, DoUpdates: clause.AssignmentColumns(others), DoNothing: len(others) == 0}
	return r.db.WithContext(ctx).Model(new(Row)).Clauses(replace).Create(values).Error
}

// Delete removes the entity with the key and tells whether there was one.
func (r Repository[Entity, Row, Key]) Delete(ctx context.Context, key Key) (bool, error) {
	result := r.db.WithContext(ctx).Where(clause.Eq{Column: clause.PrimaryColumn, Value: key}).Delete(new(Row))
	return result.RowsAffected > 0, result.Error
}

// One is the entity an own query of the repository finds; false if there is none, an error if there are several.
func (r Repository[Entity, Row, Key]) One(query *gorm.DB) (Entity, bool, error) {
	var none Entity
	found, err := r.List(query.Limit(2))
	switch {
	case err != nil || len(found) == 0:
		return none, false, err
	case len(found) > 1:
		return none, false, fmt.Errorf("database: several entries of %T match, want one", none)
	default:
		return found[0], true, nil
	}
}

// List are the entities an own query of the repository finds.
func (r Repository[Entity, Row, Key]) List(query *gorm.DB) ([]Entity, error) {
	var rows []Row
	if err := query.Find(&rows).Error; err != nil {
		return nil, err
	}
	entities := make([]Entity, len(rows))
	for i, row := range rows {
		entities[i] = r.toEntity(row)
	}
	return entities, nil
}
