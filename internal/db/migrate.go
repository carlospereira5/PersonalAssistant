package db

import (
	"context"
	"database/sql"
	"fmt"
)

// schemaVersion is the latest applied version. Migrations are ordered and
// additive: every statement list only creates or evolves, never drops data.
const schemaVersion = 4

// migrations are applied in order. A database at version N skips every
// migration whose version is <= N, so this slice is the whole history.
var migrations = []struct {
	version    int
	statements []string
}{
	{version: 1, statements: schemaV1},
	{version: 2, statements: schemaV2},
	{version: 3, statements: schemaV3},
	{version: 4, statements: schemaV4},
}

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

// schemaV2 adds the routines write path and its run ledger. The window key
// (routine_id, window_start) is what makes one cron window idempotent.
var schemaV2 = []string{
	`CREATE TABLE routines (
		id          INTEGER PRIMARY KEY AUTOINCREMENT,
		name        TEXT NOT NULL,
		cron_expr   TEXT NOT NULL,
		prompt      TEXT NOT NULL,
		status      TEXT NOT NULL DEFAULT 'active'
		            CHECK(status IN ('active', 'paused')),
		created_at  TEXT NOT NULL,
		last_run_at TEXT,
		last_error  TEXT NOT NULL DEFAULT ''
	) STRICT;`,

	`CREATE TABLE routine_runs (
		routine_id   INTEGER NOT NULL REFERENCES routines(id) ON DELETE CASCADE,
		window_start TEXT NOT NULL,
		status       TEXT NOT NULL DEFAULT 'running'
		             CHECK(status IN ('running', 'done', 'failed')),
		started_at   TEXT NOT NULL,
		finished_at  TEXT,
		error        TEXT NOT NULL DEFAULT '',
		message_id   INTEGER,
		PRIMARY KEY (routine_id, window_start)
	) STRICT;`,
	`CREATE INDEX idx_routine_runs_window ON routine_runs(window_start);`,
}

// schemaV3 adds an optional end to routines. It is what turns a cron into a
// one-off: the routine fires on schedule but stops being considered after
// ends_at. Additive and nullable, so v2 rows keep repeating as before.
var schemaV3 = []string{
	`ALTER TABLE routines ADD COLUMN ends_at TEXT;`,
}

// schemaV4 adds the diary timeline: the day's milestones with their local
// hour. Additive and defaulted to an empty list, so v3 entries keep working
// until the next regeneration fills it.
var schemaV4 = []string{
	`ALTER TABLE diary_entries ADD COLUMN timeline TEXT NOT NULL DEFAULT '[]';`,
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

		for _, m := range migrations {
			if current >= m.version {
				continue
			}
			for _, stmt := range m.statements {
				if _, err := tx.ExecContext(ctx, stmt); err != nil {
					return fmt.Errorf("db: apply schema v%d: %w", m.version, err)
				}
			}
			s.Logger.Info("Schema migrated", "version", m.version)
		}

		// PRAGMA does not accept placeholders; the value is a package constant.
		if _, err := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", schemaVersion)); err != nil {
			return fmt.Errorf("db: set user_version: %w", err)
		}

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
