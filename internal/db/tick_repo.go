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

// TickRepo records tick windows. The primary key (kind, window_start) is what
// makes a tick idempotent: a window runs once, or is retried after a failure.
type TickRepo struct {
	store  *Store
	logger *charm.Logger
}

// NewTickRepo builds a TickRepo on top of the store.
func NewTickRepo(store *Store) *TickRepo {
	return &TickRepo{store: store, logger: store.Logger.WithPrefix("Ticks")}
}

var _ domain.TickRepository = (*TickRepo)(nil)

// Claim reserves a window. It returns true when this caller must run it:
// either the window is new, or a previous attempt failed and is being retried.
func (r *TickRepo) Claim(ctx context.Context, kind domain.TickKind, windowStart time.Time) (bool, error) {
	window := formatTime(windowStart)
	now := formatTime(time.Now())

	claimed := false
	err := r.store.withTx(ctx, func(tx *sql.Tx) error {
		var status string
		err := tx.QueryRowContext(ctx,
			`SELECT status FROM tick_runs WHERE kind = ? AND window_start = ?`,
			string(kind), window,
		).Scan(&status)

		switch {
		case errors.Is(err, sql.ErrNoRows):
			if _, err := tx.ExecContext(ctx,
				`INSERT INTO tick_runs (kind, window_start, status, started_at)
				 VALUES (?, ?, 'running', ?)`,
				string(kind), window, now,
			); err != nil {
				return fmt.Errorf("ticks: insert %s %s: %w", kind, window, err)
			}
			claimed = true

		case err != nil:
			return fmt.Errorf("ticks: read %s %s: %w", kind, window, err)

		case domain.TickStatus(status) == domain.TickFailed:
			if _, err := tx.ExecContext(ctx,
				`UPDATE tick_runs
				 SET status = 'running', started_at = ?, finished_at = NULL, error = ''
				 WHERE kind = ? AND window_start = ?`,
				now, string(kind), window,
			); err != nil {
				return fmt.Errorf("ticks: retake %s %s: %w", kind, window, err)
			}
			claimed = true
		}

		return nil
	})
	if err != nil {
		return false, err
	}
	return claimed, nil
}

// MarkDone closes a claimed window successfully.
func (r *TickRepo) MarkDone(ctx context.Context, kind domain.TickKind, windowStart time.Time) error {
	res, err := r.store.ExecContext(ctx,
		`UPDATE tick_runs SET status = 'done', finished_at = ?, error = ''
		 WHERE kind = ? AND window_start = ?`,
		formatTime(time.Now()), string(kind), formatTime(windowStart))
	if err != nil {
		return fmt.Errorf("ticks: mark done %s: %w", kind, err)
	}
	return requireRow(res, "ticks", 0)
}

// MarkFailed records a failed attempt so the next claim can retry the window.
func (r *TickRepo) MarkFailed(ctx context.Context, kind domain.TickKind, windowStart time.Time, cause string) error {
	res, err := r.store.ExecContext(ctx,
		`UPDATE tick_runs SET status = 'failed', finished_at = ?, error = ?
		 WHERE kind = ? AND window_start = ?`,
		formatTime(time.Now()), cause, string(kind), formatTime(windowStart))
	if err != nil {
		return fmt.Errorf("ticks: mark failed %s: %w", kind, err)
	}
	return requireRow(res, "ticks", 0)
}
