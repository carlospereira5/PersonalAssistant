package db

import (
	"context"
	"path/filepath"
	"testing"

	charm "github.com/charmbracelet/log"
)

// newTestStore opens a migrated database in a temporary directory and closes
// it when the test ends.
func newTestStore(t *testing.T) *Store {
	t.Helper()

	path := filepath.Join(t.TempDir(), "test.db")
	store, err := Open(context.Background(), path, charm.NewWithOptions(nil, charm.Options{
		Level: charm.FatalLevel,
	}))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { store.Close() })

	if err := store.Migrate(context.Background()); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return store
}

func TestMigrateIsIdempotent(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()

	if err := store.Migrate(ctx); err != nil {
		t.Fatalf("second migrate: %v", err)
	}

	version, err := store.SchemaVersion(ctx)
	if err != nil {
		t.Fatalf("schema version: %v", err)
	}
	if version != schemaVersion {
		t.Fatalf("schema version = %d, want %d", version, schemaVersion)
	}
}

func TestMigrateCreatesEveryTable(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()

	tables := []string{
		"messages", "tasks", "initiatives", "diary_entries",
		"tick_runs", "user_profile_versions", "routines", "routine_runs",
	}
	for _, table := range tables {
		var name string
		err := store.QueryRowContext(ctx,
			`SELECT name FROM sqlite_master WHERE type = 'table' AND name = ?`, table,
		).Scan(&name)
		if err != nil {
			t.Fatalf("table %s missing: %v", table, err)
		}
	}
}

func TestTasksDeadlineIsNullable(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()

	if _, err := store.ExecContext(ctx,
		`INSERT INTO tasks (name, deadline) VALUES ('sin fecha', NULL)`,
	); err != nil {
		t.Fatalf("insert task without deadline: %v", err)
	}
}
