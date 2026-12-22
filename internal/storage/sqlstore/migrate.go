package sqlstore

import (
	"context"
	"embed"
	"fmt"
	"io/fs"
	"log/slog"
	"sort"
	"strconv"
	"strings"
	"time"
)

//go:embed migrations/sqlite/0001_init.up.sql migrations/sqlite/0001_init.down.sql migrations/postgres/0001_init.up.sql migrations/postgres/0001_init.down.sql
var migrationsFS embed.FS

// migrate applies pending embedded migrations, tracked in schema_migrations.
// The schema is dialect-neutral, so the same migration files serve both
// SQLite and PostgreSQL (placeholder rebinding is applied per statement).
func (s *Store) migrate(ctx context.Context) error {
	if _, err := s.db.ExecContext(ctx, s.bind(`CREATE TABLE IF NOT EXISTS schema_migrations
		(version INTEGER PRIMARY KEY, name TEXT NOT NULL, applied_at TEXT NOT NULL)`)); err != nil {
		return fmt.Errorf("create schema_migrations: %w", err)
	}
	var current int64
	if err := s.db.QueryRowContext(ctx,
		s.bind(`SELECT COALESCE(MAX(version), 0) FROM schema_migrations`)).Scan(&current); err != nil {
		return fmt.Errorf("read schema version: %w", err)
	}
	paths, err := fs.Glob(migrationsFS, "migrations/"+s.dialect+"/*.up.sql")
	if err != nil {
		return err
	}
	sort.Strings(paths)
	for _, p := range paths {
		version, name, err := parseMigrationPath(p)
		if err != nil {
			return err
		}
		if version <= current {
			continue
		}
		content, err := migrationsFS.ReadFile(p)
		if err != nil {
			return err
		}
		if err := s.applyMigration(ctx, version, name, string(content)); err != nil {
			return fmt.Errorf("migration %s: %w", name, err)
		}
		s.log.Info("applied migration", "name", name, "version", version, "dialect", s.dialect)
	}
	return nil
}

func (s *Store) applyMigration(ctx context.Context, version int64, name, content string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, stmt := range splitStatements(content) {
		if _, err := tx.ExecContext(ctx, s.bind(stmt)); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO schema_migrations (version, name, applied_at)
		VALUES (?,?,?)`), version, name, time.Now().UTC().Format(time.RFC3339)); err != nil {
		return err
	}
	return tx.Commit()
}

func parseMigrationPath(p string) (int64, string, error) {
	base := p
	if idx := strings.LastIndexByte(p, '/'); idx >= 0 {
		base = p[idx+1:]
	}
	numPart := strings.SplitN(base, "_", 2)[0]
	version, err := strconv.ParseInt(numPart, 10, 64)
	if err != nil {
		return 0, base, fmt.Errorf("invalid migration version in %q: %w", base, err)
	}
	return version, strings.TrimSuffix(base, ".up.sql"), nil
}

// splitStatements splits a migration file into individual statements on
// semicolons. The MockLLM schema deliberately avoids semicolons inside
// string literals so a simple split is safe.
func splitStatements(content string) []string {
	var out []string
	for _, stmt := range strings.Split(content, ";") {
		stmt = strings.TrimSpace(stmt)
		if stmt == "" {
			continue
		}
		out = append(out, stmt)
	}
	return out
}

var _ = slog.Default // keep slog import for Store.log usage clarity
