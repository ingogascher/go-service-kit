// Package postgres is what the kit needs from PostgreSQL alone: the connections with a record of every call in the
// trace (duration and address of the database, a failed call as error, never a value of the query), for the package
// database. A service opens its database with database.Open.
package postgres

import (
	"database/sql" // policy: allow — das ORM bekommt die Verbindungen des Treibers
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"        // policy: allow — öffnet Postgres mit dem Tracer
	"github.com/jackc/pgx/v5/stdlib" // policy: allow — öffnet Postgres mit dem Tracer
)

// limit ends a query and the attempt to connect; a project cannot change it.
const limit = 3 * time.Second

// Connections are the connections to the database of the URL. Their calls stand in the trace of the context they are
// made with; one without a span in its context is a trace of its own. A query ends with an error after three seconds,
// waiting for a lock included, and so does the attempt to connect to an address; the URL cannot lengthen it.
func Connections(url string) (*sql.DB, error) {
	cfg, err := pgx.ParseConfig(url)
	if err != nil {
		return nil, err
	}
	cfg.Tracer = newCallTracer(cfg)
	cfg.ConnectTimeout = limit
	cfg.RuntimeParams["statement_timeout"] = strconv.FormatInt(limit.Milliseconds(), 10)
	return stdlib.OpenDB(*cfg), nil
}
