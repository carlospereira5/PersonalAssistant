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

// TaskRepo stores tasks. Deadline is optional: NULL means "no date yet".
type TaskRepo struct {
	store  *Store
	logger *charm.Logger
}

// NewTaskRepo builds a TaskRepo on top of the store.
func NewTaskRepo(store *Store) *TaskRepo {
	return &TaskRepo{store: store, logger: store.Logger.WithPrefix("Tasks")}
}

var _ domain.TaskRepository = (*TaskRepo)(nil)

// Create inserts a task and returns its id.
func (r *TaskRepo) Create(ctx context.Context, name string, deadline *time.Time, description string) (int64, error) {
	var dl any
	if deadline != nil {
		dl = formatTime(*deadline)
	}

	res, err := r.store.ExecContext(ctx,
		`INSERT INTO tasks (name, deadline, status, description) VALUES (?, ?, 'PENDING', ?)`,
		name, dl, description,
	)
	if err != nil {
		return 0, fmt.Errorf("tasks: create: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("tasks: last id: %w", err)
	}
	return id, nil
}

// GetByID returns one task or domain.ErrNotFound.
func (r *TaskRepo) GetByID(ctx context.Context, id int64) (domain.Task, error) {
	row := r.store.QueryRowContext(ctx,
		`SELECT id, name, deadline, status, description FROM tasks WHERE id = ?`, id)
	task, err := scanTask(row)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Task{}, fmt.Errorf("tasks: get %d: %w", id, domain.ErrNotFound)
	}
	return task, err
}

// ListAll returns every task, undated ones last.
func (r *TaskRepo) ListAll(ctx context.Context) ([]domain.Task, error) {
	return r.list(ctx,
		`SELECT id, name, deadline, status, description FROM tasks
		 ORDER BY (deadline IS NULL), deadline, id`)
}

// ListRange returns tasks whose deadline falls in [from, to).
func (r *TaskRepo) ListRange(ctx context.Context, from, to time.Time) ([]domain.Task, error) {
	return r.list(ctx,
		`SELECT id, name, deadline, status, description FROM tasks
		 WHERE deadline IS NOT NULL AND deadline >= ? AND deadline < ?
		 ORDER BY deadline, id`,
		formatTime(from), formatTime(to))
}

// ListOverdue returns undated-free tasks past their deadline and still open.
func (r *TaskRepo) ListOverdue(ctx context.Context, now time.Time) ([]domain.Task, error) {
	return r.list(ctx,
		`SELECT id, name, deadline, status, description FROM tasks
		 WHERE deadline IS NOT NULL AND deadline < ?
		   AND status IN ('PENDING', 'IN_PROGRESS')
		 ORDER BY deadline, id`,
		formatTime(now))
}

// UpdateStatus changes a task's status.
func (r *TaskRepo) UpdateStatus(ctx context.Context, id int64, status domain.TaskStatus) error {
	res, err := r.store.ExecContext(ctx,
		`UPDATE tasks SET status = ? WHERE id = ?`, string(status), id)
	if err != nil {
		return fmt.Errorf("tasks: update status %d: %w", id, err)
	}
	return requireRow(res, "tasks", id)
}

// Delete removes a task.
func (r *TaskRepo) Delete(ctx context.Context, id int64) error {
	res, err := r.store.ExecContext(ctx, `DELETE FROM tasks WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("tasks: delete %d: %w", id, err)
	}
	return requireRow(res, "tasks", id)
}

func (r *TaskRepo) list(ctx context.Context, query string, args ...any) ([]domain.Task, error) {
	rows, err := r.store.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("tasks: query: %w", err)
	}
	defer rows.Close()

	var out []domain.Task
	for rows.Next() {
		task, err := scanTask(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, task)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("tasks: rows: %w", err)
	}
	return out, nil
}

func scanTask(row interface{ Scan(...any) error }) (domain.Task, error) {
	var (
		task     domain.Task
		deadline sql.NullString
		status   string
	)
	if err := row.Scan(&task.ID, &task.Name, &deadline, &status, &task.Description); err != nil {
		return domain.Task{}, err
	}
	if deadline.Valid {
		at, err := parseTime(deadline.String)
		if err != nil {
			return domain.Task{}, err
		}
		task.Deadline = &at
	}
	task.Status = domain.TaskStatus(status)
	return task, nil
}

// requireRow converts "no rows affected" into domain.ErrNotFound.
func requireRow(res sql.Result, entity string, id int64) error {
	affected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("%s: rows affected: %w", entity, err)
	}
	if affected == 0 {
		return fmt.Errorf("%s: %d: %w", entity, id, domain.ErrNotFound)
	}
	return nil
}
