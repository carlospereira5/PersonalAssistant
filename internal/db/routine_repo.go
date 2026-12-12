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

// RoutineRepo is the fifth write path: user-requested recurring activations.
// The run ledger lives beside it so a cron window runs at most once.
type RoutineRepo struct {
	store  *Store
	logger *charm.Logger
}

// NewRoutineRepo builds a RoutineRepo on top of the store.
func NewRoutineRepo(store *Store) *RoutineRepo {
	return &RoutineRepo{store: store, logger: store.Logger.WithPrefix("Routines")}
}

var _ domain.RoutineRepository = (*RoutineRepo)(nil)

const routineColumns = `id, name, cron_expr, prompt, status, created_at, last_run_at, last_error, ends_at`

// Insert persists a routine and returns its id.
func (r *RoutineRepo) Insert(ctx context.Context, rt domain.Routine) (int64, error) {
	createdAt := rt.CreatedAt
	if createdAt.IsZero() {
		createdAt = time.Now()
	}
	status := rt.Status
	if status == "" {
		status = domain.RoutineActive
	}

	var endsAt any
	if rt.EndsAt != nil {
		endsAt = formatTime(*rt.EndsAt)
	}

	res, err := r.store.ExecContext(ctx,
		`INSERT INTO routines (name, cron_expr, prompt, status, created_at, ends_at)
		 VALUES (?, ?, ?, ?, ?, ?)`,
		rt.Name, rt.CronExpr, rt.Prompt, string(status), formatTime(createdAt), endsAt,
	)
	if err != nil {
		return 0, fmt.Errorf("routines: insert: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("routines: last id: %w", err)
	}
	return id, nil
}

// ListActive returns the routines the tick must consider, ordered by id.
func (r *RoutineRepo) ListActive(ctx context.Context) ([]domain.Routine, error) {
	return r.query(ctx,
		`SELECT `+routineColumns+` FROM routines WHERE status = 'active' ORDER BY id`)
}

// List returns every routine, ordered by id.
func (r *RoutineRepo) List(ctx context.Context) ([]domain.Routine, error) {
	return r.query(ctx,
		`SELECT `+routineColumns+` FROM routines ORDER BY id`)
}

// CountLive reports how many routines can still fire at now. Expired one-shots
// stay in the table as history but do not consume the user's routine limit.
func (r *RoutineRepo) CountLive(ctx context.Context, now time.Time) (int, error) {
	var count int
	if err := r.store.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM routines
		 WHERE status = 'active' AND (ends_at IS NULL OR ends_at > ?)`,
		formatTime(now)).Scan(&count); err != nil {
		return 0, fmt.Errorf("routines: count live: %w", err)
	}
	return count, nil
}

// Delete removes a routine. The run ledger is removed by the foreign key
// cascade declared in the schema, inside the same statement.
func (r *RoutineRepo) Delete(ctx context.Context, id int64) error {
	res, err := r.store.ExecContext(ctx, `DELETE FROM routines WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("routines: delete %d: %w", id, err)
	}
	return requireRow(res, "routines", id)
}

// Claim reserves one window for a routine. It mirrors TickRepo.Claim: a new
// window is claimed, a failed attempt is retaken, anything else is refused.
func (r *RoutineRepo) Claim(ctx context.Context, routineID int64, windowStart time.Time) (bool, error) {
	window := formatTime(windowStart)
	now := formatTime(time.Now())

	claimed := false
	err := r.store.withTx(ctx, func(tx *sql.Tx) error {
		var status string
		err := tx.QueryRowContext(ctx,
			`SELECT status FROM routine_runs WHERE routine_id = ? AND window_start = ?`,
			routineID, window,
		).Scan(&status)

		switch {
		case errors.Is(err, sql.ErrNoRows):
			if _, err := tx.ExecContext(ctx,
				`INSERT INTO routine_runs (routine_id, window_start, status, started_at)
				 VALUES (?, ?, 'running', ?)`,
				routineID, window, now,
			); err != nil {
				return fmt.Errorf("routines: claim insert %d %s: %w", routineID, window, err)
			}
			claimed = true

		case err != nil:
			return fmt.Errorf("routines: claim read %d %s: %w", routineID, window, err)

		case domain.RoutineRunStatus(status) == domain.RoutineRunFailed:
			if _, err := tx.ExecContext(ctx,
				`UPDATE routine_runs
				 SET status = 'running', started_at = ?, finished_at = NULL, error = ''
				 WHERE routine_id = ? AND window_start = ?`,
				now, routineID, window,
			); err != nil {
				return fmt.Errorf("routines: claim retake %d %s: %w", routineID, window, err)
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

// MarkDone closes a claimed window and records the delivered message id. A
// zero messageID is stored as NULL: not every run produces a message row.
func (r *RoutineRepo) MarkDone(ctx context.Context, routineID int64, windowStart time.Time, messageID int64) error {
	window := formatTime(windowStart)
	now := formatTime(time.Now())

	var message any
	if messageID != 0 {
		message = messageID
	}

	return r.store.withTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx,
			`UPDATE routine_runs SET status = 'done', finished_at = ?, error = '', message_id = ?
			 WHERE routine_id = ? AND window_start = ?`,
			now, message, routineID, window)
		if err != nil {
			return fmt.Errorf("routines: mark done %d: %w", routineID, err)
		}
		if err := requireRow(res, "routine_runs", routineID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx,
			`UPDATE routines SET last_run_at = ?, last_error = '' WHERE id = ?`,
			now, routineID); err != nil {
			return fmt.Errorf("routines: mark done routine %d: %w", routineID, err)
		}
		return nil
	})
}

// MarkFailed records a failed attempt so the next claim can retry the window.
func (r *RoutineRepo) MarkFailed(ctx context.Context, routineID int64, windowStart time.Time, cause string) error {
	window := formatTime(windowStart)
	now := formatTime(time.Now())

	return r.store.withTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx,
			`UPDATE routine_runs SET status = 'failed', finished_at = ?, error = ?
			 WHERE routine_id = ? AND window_start = ?`,
			now, cause, routineID, window)
		if err != nil {
			return fmt.Errorf("routines: mark failed %d: %w", routineID, err)
		}
		if err := requireRow(res, "routine_runs", routineID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx,
			`UPDATE routines SET last_error = ? WHERE id = ?`,
			cause, routineID); err != nil {
			return fmt.Errorf("routines: mark failed routine %d: %w", routineID, err)
		}
		return nil
	})
}

// LastWindow returns the newest claimed window for a routine, or nil when it
// never ran. It feeds the startup catch-up.
func (r *RoutineRepo) LastWindow(ctx context.Context, routineID int64) (*time.Time, error) {
	var window sql.NullString
	err := r.store.QueryRowContext(ctx,
		`SELECT MAX(window_start) FROM routine_runs WHERE routine_id = ?`,
		routineID).Scan(&window)
	if err != nil {
		return nil, fmt.Errorf("routines: last window %d: %w", routineID, err)
	}
	if !window.Valid {
		return nil, nil
	}
	at, err := parseTime(window.String)
	if err != nil {
		return nil, err
	}
	return &at, nil
}

func (r *RoutineRepo) query(ctx context.Context, query string) ([]domain.Routine, error) {
	rows, err := r.store.QueryContext(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("routines: query: %w", err)
	}
	defer rows.Close()

	var out []domain.Routine
	for rows.Next() {
		rt, err := scanRoutine(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, rt)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("routines: rows: %w", err)
	}
	return out, nil
}

func scanRoutine(row interface{ Scan(...any) error }) (domain.Routine, error) {
	var (
		rt        domain.Routine
		status    string
		createdAt string
		lastRunAt sql.NullString
		endsAt    sql.NullString
	)
	if err := row.Scan(&rt.ID, &rt.Name, &rt.CronExpr, &rt.Prompt, &status,
		&createdAt, &lastRunAt, &rt.LastError, &endsAt); err != nil {
		return domain.Routine{}, fmt.Errorf("routines: scan: %w", err)
	}

	created, err := parseTime(createdAt)
	if err != nil {
		return domain.Routine{}, err
	}
	rt.CreatedAt = created
	rt.Status = domain.RoutineStatus(status)

	if lastRunAt.Valid {
		at, err := parseTime(lastRunAt.String)
		if err != nil {
			return domain.Routine{}, err
		}
		rt.LastRunAt = &at
	}
	if endsAt.Valid {
		at, err := parseTime(endsAt.String)
		if err != nil {
			return domain.Routine{}, err
		}
		rt.EndsAt = &at
	}
	return rt, nil
}
