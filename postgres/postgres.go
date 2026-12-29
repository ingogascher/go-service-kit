// Package postgres is what the kit needs from PostgreSQL alone: the connections with a record of every call in the
// trace (duration and address of the database, a failed call as error, never a value of the query), for the package
// database. A service opens its database with database.Open.
package postgres

import (
	"database/sql" // policy: allow — das ORM bekommt die Verbindungen des Treibers

	"github.com/jackc/pgx/v5"        // policy: allow — öffnet Postgres mit dem Tracer
	"github.com/jackc/pgx/v5/stdlib" // policy: allow — öffnet Postgres mit dem Tracer
)

// Connections are the connections to the database of the URL. Their calls stand in the trace of the context they are
// made with; one without a span in its context is a trace of its own.
func Connections(url string) (*sql.DB, error) {
	cfg, err := pgx.ParseConfig(url)
	if err != nil {
		return nil, err
	}
	cfg.Tracer = newCallTracer(cfg)
	return stdlib.OpenDB(*cfg), nil
}
