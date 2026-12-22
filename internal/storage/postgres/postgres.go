// Package postgres wires the SQL store to the PostgreSQL dialect (pgx via
// database/sql). Configure database.driver=postgres and database.dsn to use.
package postgres

import (
	"log/slog"

	"github.com/jymchng/mockllm/internal/storage/sqlstore"
)

// New opens a PostgreSQL-backed storage.Store.
func New(dsn string, maxOpen, maxIdle int, log *slog.Logger) (*sqlstore.Store, error) {
	return sqlstore.Open(sqlstore.DialectPostgres, dsn, maxOpen, maxIdle, log)
}
