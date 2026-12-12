package db

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"

	charm "github.com/charmbracelet/log"

	"github.com/carlospereira5/PersonalAssistant/internal/domain"
)

func mustInsertRoutine(t *testing.T, repo *RoutineRepo, name string, status domain.RoutineStatus) int64 {
	t.Helper()
	id, err := repo.Insert(context.Background(), domain.Routine{
		Name: name, CronExpr: "0 9 * * *", Prompt: "desayunos", Status: status,
	})
	if err != nil {
		t.Fatalf("insert routine %q: %v", name, err)
	}
	return id
}

func TestRoutineRepoInsertListCount(t *testing.T) {
	store := newTestStore(t)
	repo := NewRoutineRepo(store)
	ctx := context.Background()

	activeID := mustInsertRoutine(t, repo, "desayunos", domain.RoutineActive)
	mustInsertRoutine(t, repo, "pausada", domain.RoutinePaused)

	active, err := repo.ListActive(ctx)
	if err != nil {
		t.Fatalf("list active: %v", err)
	}
	if len(active) != 1 || active[0].ID != activeID {
		t.Fatalf("list active = %+v, want only the active routine", active)
	}
	if active[0].Status != domain.RoutineActive {
		t.Fatalf("status = %q, want active", active[0].Status)
	}

	all, err := repo.List(ctx)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(all) != 2 {
		t.Fatalf("list = %d, want 2", len(all))
	}

	now := time.Date(2026, 3, 10, 9, 0, 0, 0, testLoc)
	count, err := repo.CountLive(ctx, now)
	if err != nil {
		t.Fatalf("count live: %v", err)
	}
	if count != 1 {
		t.Fatalf("count live = %d, want 1 (the paused routine does not fire)", count)
	}
}

func TestRoutineRepoCountLiveIgnoresExpiredOneShots(t *testing.T) {
	store := newTestStore(t)
	repo := NewRoutineRepo(store)
	ctx := context.Background()
	now := time.Date(2026, 3, 10, 9, 0, 0, 0, testLoc)

	past := now.Add(-time.Hour)
	future := now.Add(time.Hour)
	for _, rt := range []domain.Routine{
		{Name: "vencida", CronExpr: "0 8 10 3 *", Prompt: "p", EndsAt: &past},
		{Name: "vigente", CronExpr: "0 10 10 3 *", Prompt: "p", EndsAt: &future},
		{Name: "recurrente", CronExpr: "0 9 * * *", Prompt: "p"},
	} {
		rt.Status = domain.RoutineActive
		rt.CreatedAt = now.Add(-2 * time.Hour)
		if _, err := repo.Insert(ctx, rt); err != nil {
			t.Fatalf("insert %q: %v", rt.Name, err)
		}
	}

	count, err := repo.CountLive(ctx, now)
	if err != nil {
		t.Fatalf("count live: %v", err)
	}
	if count != 2 {
		t.Fatalf("count live = %d, want 2 (expired one-shot excluded)", count)
	}
}

func TestRoutineRepoDeleteCascadesRuns(t *testing.T) {
	store := newTestStore(t)
	repo := NewRoutineRepo(store)
	ctx := context.Background()

	id := mustInsertRoutine(t, repo, "desayunos", domain.RoutineActive)
	window := time.Date(2026, 3, 10, 9, 0, 0, 0, testLoc)
	if claimed, err := repo.Claim(ctx, id, window); err != nil || !claimed {
		t.Fatalf("claim: claimed=%v err=%v", claimed, err)
	}

	if err := repo.Delete(ctx, id); err != nil {
		t.Fatalf("delete: %v", err)
	}

	var runs int
	if err := store.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM routine_runs WHERE routine_id = ?`, id).Scan(&runs); err != nil {
		t.Fatalf("count runs: %v", err)
	}
	if runs != 0 {
		t.Fatalf("runs after delete = %d, want 0 (cascade)", runs)
	}

	if err := repo.Delete(ctx, id); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("delete missing: err = %v, want ErrNotFound", err)
	}
}

func TestRoutineRepoClaimLifecycle(t *testing.T) {
	store := newTestStore(t)
	repo := NewRoutineRepo(store)
	ctx := context.Background()

	id := mustInsertRoutine(t, repo, "desayunos", domain.RoutineActive)
	window := time.Date(2026, 3, 10, 9, 0, 0, 0, testLoc)

	claimed, err := repo.Claim(ctx, id, window)
	if err != nil {
		t.Fatalf("first claim: %v", err)
	}
	if !claimed {
		t.Fatal("first claim = false, want true")
	}

	claimed, err = repo.Claim(ctx, id, window)
	if err != nil {
		t.Fatalf("second claim: %v", err)
	}
	if claimed {
		t.Fatal("second claim = true, want false (already running)")
	}

	if err := repo.MarkFailed(ctx, id, window, "boom"); err != nil {
		t.Fatalf("mark failed: %v", err)
	}
	claimed, err = repo.Claim(ctx, id, window)
	if err != nil {
		t.Fatalf("claim after failure: %v", err)
	}
	if !claimed {
		t.Fatal("claim after failure = false, want true (retry)")
	}

	if err := repo.MarkDone(ctx, id, window, 0); err != nil {
		t.Fatalf("mark done: %v", err)
	}
	claimed, err = repo.Claim(ctx, id, window)
	if err != nil {
		t.Fatalf("claim after done: %v", err)
	}
	if claimed {
		t.Fatal("claim after done = true, want false")
	}

	// A different routine on the same window is independent.
	other := mustInsertRoutine(t, repo, "otra", domain.RoutineActive)
	claimed, err = repo.Claim(ctx, other, window)
	if err != nil {
		t.Fatalf("claim other routine: %v", err)
	}
	if !claimed {
		t.Fatal("claim other routine = false, want true")
	}
}

func TestRoutineRepoLastWindowAndLastRun(t *testing.T) {
	store := newTestStore(t)
	repo := NewRoutineRepo(store)
	ctx := context.Background()

	id := mustInsertRoutine(t, repo, "desayunos", domain.RoutineActive)

	last, err := repo.LastWindow(ctx, id)
	if err != nil {
		t.Fatalf("last window empty: %v", err)
	}
	if last != nil {
		t.Fatalf("last window = %v, want nil", last)
	}

	window := time.Date(2026, 3, 10, 9, 0, 0, 0, testLoc)
	if claimed, err := repo.Claim(ctx, id, window); err != nil || !claimed {
		t.Fatalf("claim: claimed=%v err=%v", claimed, err)
	}
	if err := repo.MarkDone(ctx, id, window, 42); err != nil {
		t.Fatalf("mark done: %v", err)
	}

	last, err = repo.LastWindow(ctx, id)
	if err != nil {
		t.Fatalf("last window: %v", err)
	}
	if last == nil || !last.Equal(window.UTC()) {
		t.Fatalf("last window = %v, want %v", last, window.UTC())
	}

	var lastRun sql.NullString
	if err := store.QueryRowContext(ctx,
		`SELECT last_run_at FROM routines WHERE id = ?`, id).Scan(&lastRun); err != nil {
		t.Fatalf("read last_run_at: %v", err)
	}
	if !lastRun.Valid {
		t.Fatal("last_run_at not set after MarkDone")
	}

	var messageID sql.NullInt64
	if err := store.QueryRowContext(ctx,
		`SELECT message_id FROM routine_runs WHERE routine_id = ? AND window_start = ?`,
		id, formatTime(window)).Scan(&messageID); err != nil {
		t.Fatalf("read message_id: %v", err)
	}
	if !messageID.Valid || messageID.Int64 != 42 {
		t.Fatalf("message_id = %+v, want 42", messageID)
	}
}

// TestMigrateFromV1AddsRoutinesAndEndsAt simulates an existing v1 database and
// proves the ordered migrations add the routines tables and the ends_at column
// without losing prior data.
func TestMigrateFromV1AddsRoutinesAndEndsAt(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "v1.db")
	store, err := Open(ctx, path, charm.NewWithOptions(nil, charm.Options{Level: charm.FatalLevel}))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { store.Close() })

	for _, stmt := range schemaV1 {
		if _, err := store.ExecContext(ctx, stmt); err != nil {
			t.Fatalf("apply v1: %v", err)
		}
	}
	if _, err := store.ExecContext(ctx, "PRAGMA user_version = 1"); err != nil {
		t.Fatalf("set version: %v", err)
	}
	if _, err := store.ExecContext(ctx,
		`INSERT INTO messages (ts, role, content) VALUES ('2026-03-10T12:00:00Z', 'user', 'hola')`,
	); err != nil {
		t.Fatalf("seed message: %v", err)
	}

	if err := store.Migrate(ctx); err != nil {
		t.Fatalf("migrate v1->latest: %v", err)
	}

	version, err := store.SchemaVersion(ctx)
	if err != nil {
		t.Fatalf("schema version: %v", err)
	}
	if version != schemaVersion {
		t.Fatalf("version = %d, want %d", version, schemaVersion)
	}

	for _, table := range []string{"routines", "routine_runs"} {
		var name string
		if err := store.QueryRowContext(ctx,
			`SELECT name FROM sqlite_master WHERE type = 'table' AND name = ?`, table).Scan(&name); err != nil {
			t.Fatalf("table %s missing: %v", table, err)
		}
	}

	var messages int
	if err := store.QueryRowContext(ctx, `SELECT COUNT(*) FROM messages`).Scan(&messages); err != nil {
		t.Fatalf("count messages: %v", err)
	}
	if messages != 1 {
		t.Fatalf("messages after migration = %d, want 1 (data preserved)", messages)
	}
}

func TestRoutineRepoEndsAtRoundTrip(t *testing.T) {
	store := newTestStore(t)
	repo := NewRoutineRepo(store)
	ctx := context.Background()

	ends := time.Date(2026, 3, 10, 9, 0, 0, 0, testLoc)
	id, err := repo.Insert(ctx, domain.Routine{
		Name: "one-off", CronExpr: "0 9 11 12 *", Prompt: "recordatorio",
		Status: domain.RoutineActive, EndsAt: &ends,
	})
	if err != nil {
		t.Fatalf("insert: %v", err)
	}

	active, err := repo.ListActive(ctx)
	if err != nil {
		t.Fatalf("list active: %v", err)
	}
	if len(active) != 1 || active[0].ID != id {
		t.Fatalf("list active = %+v", active)
	}
	if active[0].EndsAt == nil || !active[0].EndsAt.Equal(ends) {
		t.Fatalf("ends_at = %v, want %v", active[0].EndsAt, ends)
	}

	openID := mustInsertRoutine(t, repo, "sin fin", domain.RoutineActive)
	all, err := repo.List(ctx)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	for _, rt := range all {
		if rt.ID == openID && rt.EndsAt != nil {
			t.Fatalf("routine without ends_at scanned as %v", rt.EndsAt)
		}
	}
}

func TestMigrateAddsV3EndsAtToV2Database(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "v2.db")
	store, err := Open(ctx, path, charm.NewWithOptions(nil, charm.Options{Level: charm.FatalLevel}))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { store.Close() })

	for _, stmt := range schemaV1 {
		if _, err := store.ExecContext(ctx, stmt); err != nil {
			t.Fatalf("apply v1: %v", err)
		}
	}
	for _, stmt := range schemaV2 {
		if _, err := store.ExecContext(ctx, stmt); err != nil {
			t.Fatalf("apply v2: %v", err)
		}
	}
	if _, err := store.ExecContext(ctx, "PRAGMA user_version = 2"); err != nil {
		t.Fatalf("set version: %v", err)
	}
	if _, err := store.ExecContext(ctx,
		`INSERT INTO routines (name, cron_expr, prompt, status, created_at)
		 VALUES ('vieja', '0 9 * * *', 'p', 'active', '2026-03-01T12:00:00Z')`,
	); err != nil {
		t.Fatalf("seed v2 routine: %v", err)
	}

	if err := store.Migrate(ctx); err != nil {
		t.Fatalf("migrate v2->v3: %v", err)
	}

	version, err := store.SchemaVersion(ctx)
	if err != nil {
		t.Fatalf("schema version: %v", err)
	}
	if version != schemaVersion {
		t.Fatalf("version = %d, want %d", version, schemaVersion)
	}

	var ends sql.NullString
	if err := store.QueryRowContext(ctx,
		`SELECT ends_at FROM routines WHERE name = 'vieja'`).Scan(&ends); err != nil {
		t.Fatalf("read ends_at: %v", err)
	}
	if ends.Valid {
		t.Fatalf("migrated row has ends_at = %q, want NULL", ends.String)
	}
}
