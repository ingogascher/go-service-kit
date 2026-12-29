package database

import (
	"context"
	"strings"

	"gorm.io/gorm"
)

// Schema is the data model of a database, for the overview (its flag -schema reads it as JSON).
type Schema struct {
	Tables    []SchemaTable    `json:"tables"`
	Relations []SchemaRelation `json:"relations"`
}

// SchemaTable is a table with its columns and keys.
type SchemaTable struct {
	Name        string             `json:"name"`
	Columns     []SchemaColumn     `json:"columns"`
	Constraints []SchemaConstraint `json:"constraints"`
}

// SchemaColumn is a column with the general name of its type.
type SchemaColumn struct {
	Name string `json:"name"`
	Type string `json:"type"`
}

// SchemaConstraint is a key: PRIMARY KEY, UNIQUE or FOREIGN KEY.
type SchemaConstraint struct {
	Type    string   `json:"type"`
	Columns []string `json:"columns"`
}

// SchemaRelation is a foreign key from the columns of a table to its parent table.
type SchemaRelation struct {
	Table       string   `json:"table"`
	Columns     []string `json:"columns"`
	ParentTable string   `json:"parent_table"`
}

// generalTypes are the general names of the types the ORM uses in SQLite.
var generalTypes = map[string]string{
	"text": "Text", "integer": "Integer", "numeric": "Boolean", "real": "Float", "datetime": "DateTime", "blob": "Bytes",
}

// foreignKey is a foreign key as SQLite describes it.
type foreignKey struct {
	Table string // the parent table
	From  string // the column
}

// ReadSchema reads the data model of a SQLite database, such as a temporary one after all migrations of a service.
func ReadSchema(ctx context.Context, db *gorm.DB) (Schema, error) {
	db = db.WithContext(ctx)
	var schema Schema
	names, err := db.Migrator().GetTables() // policy: allow — liest das Schema für die Übersicht, keine Daten
	if err != nil {
		return schema, err
	}
	for _, name := range names {
		if strings.HasPrefix(name, "sqlite_") {
			continue
		}
		table, err := readTable(db, name)
		if err != nil {
			return schema, err
		}
		var keys []foreignKey
		if err := db.Raw("SELECT * FROM pragma_foreign_key_list(?)", name).Scan(&keys).Error; err != nil { // policy: allow — das ORM liest keine Fremdschlüssel; nur für die Übersicht
			return schema, err
		}
		for _, key := range keys {
			columns := []string{key.From}
			table.Constraints = append(table.Constraints, SchemaConstraint{Type: "FOREIGN KEY", Columns: columns})
			schema.Relations = append(schema.Relations, SchemaRelation{Table: name, Columns: columns, ParentTable: key.Table})
		}
		schema.Tables = append(schema.Tables, table)
	}
	return schema, nil
}

// readTable reads the columns, the primary key and the unique indexes of the table.
func readTable(db *gorm.DB, name string) (SchemaTable, error) {
	table := SchemaTable{Name: name}
	columns, err := db.Migrator().ColumnTypes(name) // policy: allow — liest das Schema für die Übersicht, keine Daten
	if err != nil {
		return table, err
	}
	for _, c := range columns {
		typ := strings.ToLower(c.DatabaseTypeName())
		if general, ok := generalTypes[typ]; ok {
			typ = general
		}
		table.Columns = append(table.Columns, SchemaColumn{Name: c.Name(), Type: typ})
		if primary, _ := c.PrimaryKey(); primary {
			table.Constraints = append(table.Constraints, SchemaConstraint{Type: "PRIMARY KEY", Columns: []string{c.Name()}})
		}
	}
	indexes, err := db.Migrator().GetIndexes(name) // policy: allow — liest das Schema für die Übersicht, keine Daten
	if err != nil {
		return table, err
	}
	for _, index := range indexes {
		primary, _ := index.PrimaryKey()
		if unique, _ := index.Unique(); unique && !primary {
			table.Constraints = append(table.Constraints, SchemaConstraint{Type: "UNIQUE", Columns: index.Columns()})
		}
	}
	return table, nil
}
