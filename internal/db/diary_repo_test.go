package db

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	charm "github.com/charmbracelet/log"

	"github.com/carlospereira5/PersonalAssistant/internal/domain"
)

func TestDiaryRepoTimelineRoundTrip(t *testing.T) {
	store := newTestStore(t)
	repo := NewDiaryRepo(store)
	ctx := context.Background()
	day := time.Date(2026, 3, 10, 0, 0, 0, 0, testLoc)

	entry := domain.DiaryEntry{
		Day:        day,
		Summary:    "Fui al banco.",
		Highlights: []string{"Banco"},
		Timeline: []domain.TimelinePoint{
			{At: "09:05", Text: "Salió del trabajo"},
			{At: "13:41", Text: "Fue al banco"},
		},
		SourceIDs: []int64{1, 2},
		CreatedAt: time.Date(2026, 3, 10, 23, 59, 0, 0, testLoc),
	}
	if err := repo.Upsert(ctx, entry); err != nil {
		t.Fatalf("upsert: %v", err)
	}

	got, err := repo.Get(ctx, day, testLoc)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if len(got.Timeline) != 2 {
		t.Fatalf("timeline = %v", got.Timeline)
	}
	if got.Timeline[0].At != "09:05" || got.Timeline[0].Text != "Salió del trabajo" {
		t.Fatalf("first point = %+v", got.Timeline[0])
	}
	if got.Timeline[1].At != "13:41" || got.Timeline[1].Text != "Fue al banco" {
		t.Fatalf("second point = %+v", got.Timeline[1])
	}

	list, err := repo.ListRange(ctx, day, day.AddDate(0, 0, 1), testLoc)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(list) != 1 || len(list[0].Timeline) != 2 {
		t.Fatalf("list = %+v", list)
	}
}

// TestMigrateFromV3AddsTimeline simulates a v3 database (no timeline column)
// and proves the v4 migration adds it defaulted to an empty list without
// touching the existing entry.
func TestMigrateFromV3AddsTimeline(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "v3.db")
	store, err := Open(ctx, path, charm.NewWithOptions(nil, charm.Options{Level: charm.FatalLevel}))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { store.Close() })

	for _, schema := range [][]string{schemaV1, schemaV2, schemaV3} {
		for _, stmt := range schema {
			if _, err := store.ExecContext(ctx, stmt); err != nil {
				t.Fatalf("apply v3 schema: %v", err)
			}
		}
	}
	if _, err := store.ExecContext(ctx, "PRAGMA user_version = 3"); err != nil {
		t.Fatalf("set version: %v", err)
	}
	if _, err := store.ExecContext(ctx,
		`INSERT INTO diary_entries (day, summary, highlights, source_ids, created_at)
		 VALUES ('2026-03-10', 'viejo', '["a"]', '[]', '2026-03-10T23:59:00Z')`,
	); err != nil {
		t.Fatalf("seed v3 entry: %v", err)
	}

	if err := store.Migrate(ctx); err != nil {
		t.Fatalf("migrate v3->latest: %v", err)
	}

	version, err := store.SchemaVersion(ctx)
	if err != nil {
		t.Fatalf("schema version: %v", err)
	}
	if version != schemaVersion {
		t.Fatalf("version = %d, want %d", version, schemaVersion)
	}

	var summary, timeline string
	if err := store.QueryRowContext(ctx,
		`SELECT summary, timeline FROM diary_entries WHERE day = '2026-03-10'`).Scan(&summary, &timeline); err != nil {
		t.Fatalf("read migrated entry: %v", err)
	}
	if summary != "viejo" {
		t.Fatalf("summary after migration = %q, want the old one (data preserved)", summary)
	}
	if timeline != "[]" {
		t.Fatalf("timeline after migration = %q, want []", timeline)
	}

	// A second run must be a no-op: migrations are idempotent.
	if err := store.Migrate(ctx); err != nil {
		t.Fatalf("second migrate: %v", err)
	}
}
