package profile

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/carlospereira5/PersonalAssistant/internal/db"
	"github.com/carlospereira5/PersonalAssistant/internal/files"
)

func newStore(t *testing.T) (*Store, *db.ProfileRepo, string) {
	t.Helper()
	ctx := context.Background()
	handle, err := db.Open(ctx, filepath.Join(t.TempDir(), "test.db"), nil)
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { handle.Close() })
	if err := handle.Migrate(ctx); err != nil {
		t.Fatalf("Migrate: %v", err)
	}

	repo := db.NewProfileRepo(handle)
	path := filepath.Join(t.TempDir(), "USER.md")
	store, err := New(Config{Path: path, Versions: repo})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return store, repo, path
}

func TestCurrentTreatsMissingFileAsEmpty(t *testing.T) {
	store, _, _ := newStore(t)

	content, err := store.Current(context.Background())
	if err != nil {
		t.Fatalf("Current: %v", err)
	}
	if content != "" {
		t.Fatalf("content = %q, want empty", content)
	}
}

func TestApplyWritesAndVersionsTheReplacedContent(t *testing.T) {
	ctx := context.Background()
	store, repo, path := newStore(t)

	version, err := store.Apply(ctx, "El usuario vive en Buenos Aires.\n", "user")
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}

	content, err := files.Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if content != "El usuario vive en Buenos Aires.\n" {
		t.Fatalf("file = %q", content)
	}

	latest, err := repo.Latest(ctx)
	if err != nil {
		t.Fatalf("Latest: %v", err)
	}
	if version != latest.ID {
		t.Fatalf("version = %d, latest id = %d", version, latest.ID)
	}
	if latest.Content != "" {
		t.Fatalf("replaced version = %q, want the empty profile", latest.Content)
	}
}

func TestApplySkipsUnchangedContent(t *testing.T) {
	ctx := context.Background()
	store, repo, _ := newStore(t)

	if _, err := store.Apply(ctx, "mismo\n", "user"); err != nil {
		t.Fatalf("Apply: %v", err)
	}

	version, err := store.Apply(ctx, "mismo\n", "user")
	if err != nil {
		t.Fatalf("Apply again: %v", err)
	}
	if version != 0 {
		t.Fatalf("version = %d, want 0 for an unchanged profile", version)
	}

	count, err := repo.Count(ctx)
	if err != nil {
		t.Fatalf("Count: %v", err)
	}
	if count != 1 {
		t.Fatalf("versions = %d, want 1 (only the first write)", count)
	}
}

func TestRollbackRestoresThePreviousProfile(t *testing.T) {
	ctx := context.Background()
	store, repo, path := newStore(t)

	if _, err := store.Apply(ctx, "primera\n", "user"); err != nil {
		t.Fatalf("Apply 1: %v", err)
	}
	if _, err := store.Apply(ctx, "primera\nsegunda\n", "user"); err != nil {
		t.Fatalf("Apply 2: %v", err)
	}

	restored, err := store.Rollback(ctx)
	if err != nil {
		t.Fatalf("Rollback: %v", err)
	}
	if restored != "primera\n" {
		t.Fatalf("restored = %q", restored)
	}

	content, err := files.Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if content != "primera\n" {
		t.Fatalf("file = %q", content)
	}

	// The rollback itself was versioned, so it can be undone.
	latest, err := repo.Latest(ctx)
	if err != nil {
		t.Fatalf("Latest: %v", err)
	}
	if latest.Content != "primera\nsegunda\n" {
		t.Fatalf("latest version = %q, want the rolled-back content", latest.Content)
	}
}

func TestRollbackWithoutVersionsFails(t *testing.T) {
	store, _, _ := newStore(t)

	if _, err := store.Rollback(context.Background()); err == nil {
		t.Fatal("expected error without versions")
	}
}
