// Package database is the way of a service to its database: it opens the one named by its URL with the ORM (GORM), holds
// the base type of the repositories and applies migrations written in Go. No service code knows which database runs.
// Every call to PostgreSQL stands in the trace (package postgres).
package database

import (
	"context"
	"database/sql" // policy: allow — die Grenze der Verbindungen setzt nur das Paket des Treibers
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/glebarez/sqlite"      // policy: allow — öffnet SQLite für Tests ohne Datenbank-Server
	dialect "gorm.io/driver/postgres" // policy: allow — öffnet Postgres mit dem ORM
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/ingogascher/go-service-kit/postgres"
)

// The limits of the connections; database/sql has none by itself.
const (
	maxConnections = 10
	maxIdleTime    = 30 * time.Minute
	maxLifetime    = time.Hour
)

// Open connects to the database of the URL (DATABASE_URL): postgresql://user:password@host:5432/name, or sqlite:<file>
// for tests without a database server. A key that is already taken is gorm.ErrDuplicatedKey on both. The ORM writes no
// log: it would name values.
func Open(ctx context.Context, url string) (*gorm.DB, error) {
	conn, dialector, err := connect(url)
	if err != nil {
		return nil, fmt.Errorf("database: %w", err)
	}
	conn.SetMaxOpenConns(maxConnections)
	conn.SetMaxIdleConns(maxConnections)
	conn.SetConnMaxIdleTime(maxIdleTime)
	conn.SetConnMaxLifetime(maxLifetime)
	err = conn.PingContext(ctx)
	var db *gorm.DB
	if err == nil {
		// QueryFields names the columns instead of *: PostgreSQL refuses a prepared SELECT * once after a new column.
		db, err = gorm.Open(dialector, &gorm.Config{
			QueryFields:          true,
			DisableAutomaticPing: true, Logger: logger.Discard, SkipDefaultTransaction: true, TranslateError: true,
		})
	}
	if err != nil {
		return nil, errors.Join(fmt.Errorf("database: %w", err), conn.Close())
	}
	return db, nil
}

// connect is the pool of connections to the database of the URL and its dialect.
func connect(url string) (*sql.DB, gorm.Dialector, error) {
	scheme, rest, _ := strings.Cut(url, ":")
	switch scheme {
	case "postgres", "postgresql":
		conn, err := postgres.Connections(url)
		return conn, dialect.New(dialect.Config{Conn: conn}), err
	case "sqlite":
		// A transaction takes the write lock at its start, so one that reads first and then writes never fails for it.
		conn, err := sql.Open(sqlite.DriverName, "file:"+rest+
			"?_pragma=foreign_keys(1)&_pragma=busy_timeout(10000)&_pragma=journal_mode(WAL)&_txlock=immediate")
		return conn, &sqlite.Dialector{Conn: conn}, err
	default:
		return nil, nil, errors.New("the URL must begin with the scheme postgresql or sqlite")
	}
}

// Close closes the connections of the database.
func Close(db *gorm.DB) error {
	conn, err := db.DB() // policy: allow — das ORM schließt Verbindungen nicht selbst
	if err != nil {
		return err
	}
	return conn.Close()
}
