// Package database is the way of a service to its database: it opens the one named by its URL with the ORM (GORM), holds
// the base type of the repositories and applies migrations written in Go. No service code knows which database runs.
package database

import (
	"context"
	"errors"

	"gorm.io/gorm"
)

var errNotImplemented = errors.New("not implemented")

// Open connects to the database of the URL (DATABASE_URL): postgresql://user:password@host:5432/name, or sqlite:<file>
// for tests without a database server.
func Open(_ context.Context, _ string) (*gorm.DB, error) {
	return nil, errNotImplemented
}

// Close closes the connections of the database.
func Close(_ *gorm.DB) error {
	return errNotImplemented
}
