package db

import (
	"context"
	"database/sql"
	"fmt"
)

// schemaVersion is bumped whenever schemaV1 gains a version. On a greenfield
// database it starts at 1; future changes ship as ordered migrations.
const schemaVersion = 1

// schemaV1 is the complete initial schema. There is no legacy database to
// migrate: this is written once, and every table is STRICT.
var schemaV1 = []string{
	`CREATE TABLE messages (
		id      INTEGER PRIMARY KEY AUTOINCREMENT,
		ts      TEXT NOT NULL,
		role    TEXT NOT NULL CHECK(role IN ('user', 'agent')),
		content TEXT NOT NULL,
		mode    TEXT NOT NULL DEFAULT 'reactive' CHECK(mode IN ('reactive', 'proactive'))
	) STRICT;`,
	`CREATE INDEX idx_messages_ts ON messages(ts);`,

	`CREATE TABLE tasks (
		id          INTEGER PRIMARY KEY AUTOINCREMENT,
		name        TEXT NOT NULL,
		deadline    TEXT,
		status      TEXT NOT NULL DEFAULT 'PENDING'
		            CHECK(status IN ('PENDING', 'IN_PROGRESS', 'DONE', 'CANCELLED')),
		description TEXT NOT NULL DEFAULT ''
	) STRICT;`,

	`CREATE TABLE initiatives (
		id          INTEGER PRIMARY KEY AUTOINCREMENT,
		sent_at     TEXT NOT NULL,
		topic       TEXT NOT NULL,
		message     TEXT NOT NULL,
		status      TEXT NOT NULL DEFAULT 'pending'
		            CHECK(status IN ('pending', 'answered', 'expired')),
		answered_at TEXT
	) STRICT;`,
	`CREATE INDEX idx_initiatives_sent_at ON initiatives(sent_at);`,

	`CREATE TABLE diary_entries (
		day        TEXT PRIMARY KEY,
		summary    TEXT NOT NULL,
		highlights TEXT NOT NULL DEFAULT '[]',
		source_ids TEXT NOT NULL DEFAULT '[]',
		created_at TEXT NOT NULL
	) STRICT;`,

	`CREATE TABLE tick_runs (
		kind         TEXT NOT NULL CHECK(kind IN ('hourly', 'daily', 'weekly')),
		window_start TEXT NOT NULL,
		status       TEXT NOT NULL DEFAULT 'running'
		             CHECK(status IN ('running', 'done', 'failed')),
		started_at   TEXT NOT NULL,
		finished_at  TEXT,
		error        TEXT NOT NULL DEFAULT '',
		PRIMARY KEY (kind, window_start)
	) STRICT;`,

	`CREATE TABLE user_profile_versions (
		id           INTEGER PRIMARY KEY AUTOINCREMENT,
		content_hash TEXT NOT NULL,
		content      TEXT NOT NULL,
		created_at   TEXT NOT NULL
	) STRICT;`,
}

// Migrate brings the database to schemaVersion. It is idempotent: running it
// on an up-to-date database does nothing.
func (s *Store) Migrate(ctx context.Context) error {
	return s.withTx(ctx, func(tx *sql.Tx) error {
		var current int
		if err := tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&current); err != nil {
			return fmt.Errorf("db: read user_version: %w", err)
		}
		if current >= schemaVersion {
			return nil
		}

		for _, stmt := range schemaV1 {
			if _, err := tx.ExecContext(ctx, stmt); err != nil {
				return fmt.Errorf("db: apply schema v1: %w", err)
			}
		}

		// PRAGMA does not accept placeholders; the value is a package constant.
		if _, err := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", schemaVersion)); err != nil {
			return fmt.Errorf("db: set user_version: %w", err)
		}

		s.Logger.Info("Schema created", "version", schemaVersion)
		return nil
	})
}

// SchemaVersion reports the version stored in the database.
func (s *Store) SchemaVersion(ctx context.Context) (int, error) {
	var version int
	if err := s.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return 0, fmt.Errorf("db: read user_version: %w", err)
	}
	return version, nil
}
