package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	charm "github.com/charmbracelet/log"

	"github.com/carlospereira5/PersonalAssistant/internal/domain"
)

// DiaryRepo stores one entry per local day. Entries are derived state:
// upserting the same day replaces it, so a re-run is always safe.
type DiaryRepo struct {
	store  *Store
	logger *charm.Logger
}

// NewDiaryRepo builds a DiaryRepo on top of the store.
func NewDiaryRepo(store *Store) *DiaryRepo {
	return &DiaryRepo{store: store, logger: store.Logger.WithPrefix("Diary")}
}

var _ domain.DiaryRepository = (*DiaryRepo)(nil)

// Upsert writes (or replaces) the entry for the entry's local day.
func (r *DiaryRepo) Upsert(ctx context.Context, e domain.DiaryEntry) error {
	highlights, err := json.Marshal(e.Highlights)
	if err != nil {
		return fmt.Errorf("diary: encode highlights: %w", err)
	}
	timeline, err := json.Marshal(e.Timeline)
	if err != nil {
		return fmt.Errorf("diary: encode timeline: %w", err)
	}
	sourceIDs, err := json.Marshal(e.SourceIDs)
	if err != nil {
		return fmt.Errorf("diary: encode source ids: %w", err)
	}
	createdAt := e.CreatedAt
	if createdAt.IsZero() {
		createdAt = time.Now()
	}

	_, err = r.store.ExecContext(ctx,
		`INSERT INTO diary_entries (day, summary, highlights, timeline, source_ids, created_at)
		 VALUES (?, ?, ?, ?, ?, ?)
		 ON CONFLICT(day) DO UPDATE SET
		   summary    = excluded.summary,
		   highlights = excluded.highlights,
		   timeline   = excluded.timeline,
		   source_ids = excluded.source_ids,
		   created_at = excluded.created_at`,
		e.Day.Format("2006-01-02"), e.Summary, string(highlights), string(timeline), string(sourceIDs), formatTime(createdAt),
	)
	if err != nil {
		return fmt.Errorf("diary: upsert %s: %w", e.Day.Format("2006-01-02"), err)
	}
	return nil
}

// Get returns the entry for a local day or domain.ErrNotFound.
func (r *DiaryRepo) Get(ctx context.Context, day time.Time, loc *time.Location) (domain.DiaryEntry, error) {
	key := dayKey(day, loc)
	row := r.store.QueryRowContext(ctx,
		`SELECT day, summary, highlights, timeline, source_ids, created_at FROM diary_entries WHERE day = ?`, key)

	var (
		rawDay, summary, rawHighlights, rawTimeline, rawSourceIDs, rawCreatedAt string
	)
	if err := row.Scan(&rawDay, &summary, &rawHighlights, &rawTimeline, &rawSourceIDs, &rawCreatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return domain.DiaryEntry{}, fmt.Errorf("diary: %s: %w", key, domain.ErrNotFound)
		}
		return domain.DiaryEntry{}, fmt.Errorf("diary: scan %s: %w", key, err)
	}

	entry, err := decodeDiary(rawDay, summary, rawHighlights, rawTimeline, rawSourceIDs, rawCreatedAt, loc)
	if err != nil {
		return domain.DiaryEntry{}, err
	}
	return entry, nil
}

// ListRange returns entries in [from, to), both resolved as local days.
func (r *DiaryRepo) ListRange(ctx context.Context, from, to time.Time, loc *time.Location) ([]domain.DiaryEntry, error) {
	rows, err := r.store.QueryContext(ctx,
		`SELECT day, summary, highlights, timeline, source_ids, created_at FROM diary_entries
		 WHERE day >= ? AND day < ? ORDER BY day`,
		dayKey(from, loc), dayKey(to, loc))
	if err != nil {
		return nil, fmt.Errorf("diary: query: %w", err)
	}
	defer rows.Close()

	var out []domain.DiaryEntry
	for rows.Next() {
		var (
			rawDay, summary, rawHighlights, rawTimeline, rawSourceIDs, rawCreatedAt string
		)
		if err := rows.Scan(&rawDay, &summary, &rawHighlights, &rawTimeline, &rawSourceIDs, &rawCreatedAt); err != nil {
			return nil, fmt.Errorf("diary: scan: %w", err)
		}
		entry, err := decodeDiary(rawDay, summary, rawHighlights, rawTimeline, rawSourceIDs, rawCreatedAt, loc)
		if err != nil {
			return nil, err
		}
		out = append(out, entry)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("diary: rows: %w", err)
	}
	return out, nil
}

func decodeDiary(rawDay, summary, rawHighlights, rawTimeline, rawSourceIDs, rawCreatedAt string, loc *time.Location) (domain.DiaryEntry, error) {
	day, err := parseDayKey(rawDay, loc)
	if err != nil {
		return domain.DiaryEntry{}, err
	}
	createdAt, err := parseTime(rawCreatedAt)
	if err != nil {
		return domain.DiaryEntry{}, err
	}

	entry := domain.DiaryEntry{Day: day, Summary: summary, CreatedAt: createdAt}
	if err := json.Unmarshal([]byte(rawHighlights), &entry.Highlights); err != nil {
		return domain.DiaryEntry{}, fmt.Errorf("diary: decode highlights of %s: %w", rawDay, err)
	}
	if err := json.Unmarshal([]byte(rawTimeline), &entry.Timeline); err != nil {
		return domain.DiaryEntry{}, fmt.Errorf("diary: decode timeline of %s: %w", rawDay, err)
	}
	if err := json.Unmarshal([]byte(rawSourceIDs), &entry.SourceIDs); err != nil {
		return domain.DiaryEntry{}, fmt.Errorf("diary: decode source ids of %s: %w", rawDay, err)
	}
	return entry, nil
}
