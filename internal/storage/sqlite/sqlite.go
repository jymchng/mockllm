// Package sqlite wires the SQL store to the SQLite dialect (modernc, pure
// Go, no CGO). This is the default development driver.
package sqlite

import (
	"log/slog"

	"github.com/jymchng/mockllm/internal/storage/sqlstore"
)

// New opens a SQLite-backed storage.Store.
func New(dsn string, maxOpen, maxIdle int, log *slog.Logger) (*sqlstore.Store, error) {
	return sqlstore.Open(sqlstore.DialectSQLite, dsn, maxOpen, maxIdle, log)
}
