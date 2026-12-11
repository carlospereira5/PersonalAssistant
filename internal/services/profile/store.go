// Package profile owns the only writer of USER.md: it versions the content it
// is about to replace, then writes the new profile atomically. Both the weekly
// reconciliation and the reactive `remember` tool go through it, so the file
// has a single versioning path and one audit trail.
package profile

import (
	"context"
	"errors"
	"fmt"
	"os"

	charm "github.com/charmbracelet/log"

	"github.com/carlospereira5/PersonalAssistant/internal/domain"
	"github.com/carlospereira5/PersonalAssistant/internal/files"
)

// Config wires the profile store.
type Config struct {
	// Path is the USER.md file. It is the source of truth.
	Path string
	// Versions keeps the replaced snapshots so a write can be rolled back.
	Versions domain.ProfileRepository
	Logger   *charm.Logger
}

// Store writes USER.md atomically and versions every replaced state.
type Store struct {
	path     string
	versions domain.ProfileRepository
	logger   *charm.Logger
}

// New validates the wiring.
func New(cfg Config) (*Store, error) {
	switch {
	case cfg.Path == "":
		return nil, fmt.Errorf("profile: Path is required")
	case cfg.Versions == nil:
		return nil, fmt.Errorf("profile: Versions is required")
	}

	logger := cfg.Logger
	if logger == nil {
		logger = charm.Default()
	}

	return &Store{
		path:     cfg.Path,
		versions: cfg.Versions,
		logger:   logger.WithPrefix("Profile"),
	}, nil
}

// Path returns the USER.md path this store writes.
func (s *Store) Path() string { return s.path }

// Current reads USER.md. A missing file is an empty profile, not an error.
func (s *Store) Current(ctx context.Context) (string, error) {
	exists, err := files.Exists(s.path)
	if err != nil {
		return "", err
	}
	if !exists {
		return "", nil
	}
	content, err := files.Load(s.path)
	if err != nil {
		if os.IsNotExist(err) {
			return "", nil
		}
		return "", fmt.Errorf("profile: read: %w", err)
	}
	return content, nil
}

// Apply versions the current content (so it can be rolled back), then writes
// next atomically. source tags the caller in the audit log ("user", "weekly").
//
// It returns the id of the saved version (the replaced state), or 0 when next
// equals the current content and nothing was written.
func (s *Store) Apply(ctx context.Context, next, source string) (int64, error) {
	current, err := s.Current(ctx)
	if err != nil {
		return 0, err
	}

	if next == current {
		s.logger.Debug("Profile unchanged", "source", source, "bytes", len(next))
		return 0, nil
	}

	replacedHash := files.Hash(current)
	version, err := s.versions.Save(ctx, replacedHash, current)
	if err != nil {
		return 0, fmt.Errorf("profile: save version: %w", err)
	}

	if err := files.SaveAtomic(s.path, next); err != nil {
		return 0, fmt.Errorf("profile: write: %w", err)
	}

	s.logger.Info("Profile updated",
		"source", source,
		"bytes", len(next),
		"hash", shortHash(files.Hash(next)),
		"replaced_version", version,
		"replaced_hash", shortHash(replacedHash))
	return version, nil
}

// Rollback restores the newest saved version. The replaced content is stored
// as a new version, so a rollback can itself be undone.
func (s *Store) Rollback(ctx context.Context) (string, error) {
	latest, err := s.versions.Latest(ctx)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return "", fmt.Errorf("profile: no version to roll back to")
		}
		return "", fmt.Errorf("profile: load latest version: %w", err)
	}

	current, err := s.Current(ctx)
	if err != nil {
		return "", err
	}

	if err := files.SaveAtomic(s.path, latest.Content); err != nil {
		return "", fmt.Errorf("profile: restore: %w", err)
	}
	if current != "" && files.Hash(current) != latest.ContentHash {
		if _, err := s.versions.Save(ctx, files.Hash(current), current); err != nil {
			s.logger.Error("Could not keep the replaced profile as a version", "err", err)
		}
	}

	s.logger.Info("Profile rolled back", "version", latest.ID)
	return latest.Content, nil
}

// shortHash trims a hash for the audit log; the full value stays in the table.
func shortHash(hash string) string {
	const max = 12
	if len(hash) > max {
		return hash[:max]
	}
	return hash
}
