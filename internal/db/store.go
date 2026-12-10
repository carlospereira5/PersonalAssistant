// Package db owns the SQLite store: schema, migrations and repositories.
package db

import (
	"context"
	"database/sql"
	"fmt"

	charm "github.com/charmbracelet/log"
	_ "modernc.org/sqlite"
)

// Store is the single SQLite handle used by the whole harness.
type Store struct {
	*sql.DB
	Logger *charm.Logger
}

// Open opens the database, enables WAL and pins the pool to one connection.
// One connection removes write-lock races; callers must materialize rows
// before any slow work (for example, an LLM call).
func Open(ctx context.Context, path string, logger *charm.Logger) (*Store, error) {
	if path == "" {
		return nil, fmt.Errorf("db: path is required")
	}
	if logger == nil {
		logger = charm.Default()
	}

	dsn := "file:" + path +
		"?_pragma=foreign_keys(1)" +
		"&_pragma=journal_mode(WAL)" +
		"&_pragma=busy_timeout(5000)" +
		"&_pragma=synchronous(NORMAL)"

	handle, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("db: open %s: %w", path, err)
	}
	handle.SetMaxOpenConns(1)
	handle.SetMaxIdleConns(1)

	if err := handle.PingContext(ctx); err != nil {
		handle.Close()
		return nil, fmt.Errorf("db: ping %s: %w", path, err)
	}

	return &Store{DB: handle, Logger: logger.WithPrefix("DB")}, nil
}

// withTx runs fn inside a transaction and rolls back on error.
func (s *Store) withTx(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := s.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("db: begin: %w", err)
	}
	if err := fn(tx); err != nil {
		_ = tx.Rollback()
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("db: commit: %w", err)
	}
	return nil
}
