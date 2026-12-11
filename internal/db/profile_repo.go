package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	charm "github.com/charmbracelet/log"

	"github.com/carlospereira5/PersonalAssistant/internal/domain"
)

// ProfileRepo stores versioned snapshots of USER.md.
type ProfileRepo struct {
	store  *Store
	logger *charm.Logger
}

// NewProfileRepo builds a ProfileRepo on top of the store.
func NewProfileRepo(store *Store) *ProfileRepo {
	return &ProfileRepo{store: store, logger: store.Logger.WithPrefix("Profile")}
}

var _ domain.ProfileRepository = (*ProfileRepo)(nil)

// Save appends a new version. Versions are immutable: content is never updated.
func (r *ProfileRepo) Save(ctx context.Context, contentHash, content string) (int64, error) {
	res, err := r.store.ExecContext(ctx,
		`INSERT INTO user_profile_versions (content_hash, content, created_at) VALUES (?, ?, ?)`,
		contentHash, content, formatTime(time.Now()))
	if err != nil {
		return 0, fmt.Errorf("profile: save: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("profile: last id: %w", err)
	}
	return id, nil
}

// Latest returns the newest version or domain.ErrNotFound.
func (r *ProfileRepo) Latest(ctx context.Context) (domain.ProfileVersion, error) {
	row := r.store.QueryRowContext(ctx,
		`SELECT id, content_hash, content, created_at FROM user_profile_versions
		 ORDER BY id DESC LIMIT 1`)
	version, err := scanProfileVersion(row)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.ProfileVersion{}, fmt.Errorf("profile: latest: %w", domain.ErrNotFound)
	}
	return version, err
}

// List returns up to limit versions, newest first.
func (r *ProfileRepo) List(ctx context.Context, limit int) ([]domain.ProfileVersion, error) {
	if limit <= 0 {
		limit = 10
	}
	rows, err := r.store.QueryContext(ctx,
		`SELECT id, content_hash, content, created_at FROM user_profile_versions
		 ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, fmt.Errorf("profile: list: %w", err)
	}
	defer rows.Close()

	var out []domain.ProfileVersion
	for rows.Next() {
		version, err := scanProfileVersion(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, version)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("profile: rows: %w", err)
	}
	return out, nil
}

// Count returns the number of stored versions.
func (r *ProfileRepo) Count(ctx context.Context) (int, error) {
	var count int
	if err := r.store.QueryRowContext(ctx, `SELECT COUNT(*) FROM user_profile_versions`).Scan(&count); err != nil {
		return 0, fmt.Errorf("profile: count: %w", err)
	}
	return count, nil
}

func scanProfileVersion(row interface{ Scan(...any) error }) (domain.ProfileVersion, error) {
	var (
		version   domain.ProfileVersion
		createdAt string
	)
	if err := row.Scan(&version.ID, &version.ContentHash, &version.Content, &createdAt); err != nil {
		return domain.ProfileVersion{}, err
	}
	at, err := parseTime(createdAt)
	if err != nil {
		return domain.ProfileVersion{}, err
	}
	version.CreatedAt = at
	return version, nil
}
