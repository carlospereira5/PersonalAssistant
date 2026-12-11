package agent

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/carlospereira5/PersonalAssistant/agent/llm"
	"github.com/carlospereira5/PersonalAssistant/internal/domain"
)

// Task tool names. They are stable identifiers referenced by the specs.
const (
	ToolCreateTask       = "create_task"
	ToolListTasks        = "list_tasks"
	ToolUpdateTaskStatus = "update_task_status"
)

// deadlineLayouts are the accepted deadline formats. Date-only deadlines
// resolve to local midnight, so "2026-03-11" is the whole day, not 00:00 UTC.
var deadlineLayouts = []string{
	"2006-01-02 15:04",
	"2006-01-02T15:04:05",
	"2006-01-02",
	time.RFC3339,
}

// NewTaskTools builds the task capability: create, list by range, update state.
func NewTaskTools(repo domain.TaskRepository, loc *time.Location, now func() time.Time) []Tool {
	if now == nil {
		now = time.Now
	}

	return []Tool{
		{
			Definition: llm.ToolDef{
				Name: ToolCreateTask,
				Description: "Creates a task. The deadline is optional: omit it when the task has no date. " +
					"Accepted deadline formats: 'YYYY-MM-DD' (whole local day), 'YYYY-MM-DD HH:MM' (local time) " +
					"or RFC3339. Use the user's local date, never UTC.",
				Parameters: []llm.ParamDef{
					{Name: "name", Type: "string", Description: "Short task title"},
					{Name: "description", Type: "string", Description: "Optional details"},
					{Name: "deadline", Type: "string", Description: "Optional deadline, local time"},
				},
				Required: []string{"name"},
			},
			Run: func(ctx context.Context, args map[string]any) (map[string]any, error) {
				name, ok := stringArg(args, "name")
				if !ok {
					return nil, fmt.Errorf("name is required")
				}
				description, _ := stringArg(args, "description")

				rawDeadline, _ := stringArg(args, "deadline")
				deadline, err := parseDeadline(rawDeadline, loc)
				if err != nil {
					return nil, err
				}

				id, err := repo.Create(ctx, name, deadline, description)
				if err != nil {
					return nil, fmt.Errorf("create task: %w", err)
				}
				return map[string]any{
					"id":       id,
					"name":     name,
					"deadline": formatDeadline(deadline, loc),
				}, nil
			},
		},
		{
			Definition: llm.ToolDef{
				Name: ToolListTasks,
				Description: "Lists open tasks (PENDING or IN_PROGRESS). Ranges: 'today' (the current local day), " +
					"'week' (next seven days), 'overdue' (deadline already passed), 'undated' (no deadline), " +
					"'all' (every open task). Defaults to 'today'.",
				Parameters: []llm.ParamDef{{
					Name: "range", Type: "string", Description: "Which tasks to list",
					Enum: []string{"today", "week", "overdue", "undated", "all"},
				}},
			},
			Run: func(ctx context.Context, args map[string]any) (map[string]any, error) {
				span, _ := stringArg(args, "range")
				if span == "" {
					span = "today"
				}

				tasks, err := listTasksByRange(ctx, repo, span, now(), loc)
				if err != nil {
					return nil, err
				}

				out := make([]map[string]any, 0, len(tasks))
				for _, task := range tasks {
					out = append(out, taskToMap(task, loc))
				}
				return map[string]any{"range": span, "count": len(out), "tasks": out}, nil
			},
		},
		{
			Definition: llm.ToolDef{
				Name: ToolUpdateTaskStatus,
				Description: "Changes a task status. Use DONE when the task is finished, CANCELLED when it was " +
					"dropped, IN_PROGRESS when work started. Returns the new status.",
				Parameters: []llm.ParamDef{
					{Name: "id", Type: "integer", Description: "Task id"},
					{
						Name: "status", Type: "string", Description: "New status",
						Enum: []string{"PENDING", "IN_PROGRESS", "DONE", "CANCELLED"},
					},
				},
				Required: []string{"id", "status"},
			},
			Run: func(ctx context.Context, args map[string]any) (map[string]any, error) {
				id, ok := int64Arg(args, "id")
				if !ok {
					return nil, fmt.Errorf("id is required and must be an integer")
				}
				rawStatus, ok := stringArg(args, "status")
				if !ok {
					return nil, fmt.Errorf("status is required")
				}

				status, err := parseTaskStatus(rawStatus)
				if err != nil {
					return nil, err
				}
				if err := repo.UpdateStatus(ctx, id, status); err != nil {
					return nil, fmt.Errorf("update task %d: %w", id, err)
				}
				return map[string]any{"id": id, "status": string(status)}, nil
			},
		},
	}
}

func listTasksByRange(ctx context.Context, repo domain.TaskRepository, span string, now time.Time, loc *time.Location) ([]domain.Task, error) {
	switch span {
	case "today":
		y, m, d := now.In(loc).Date()
		start := time.Date(y, m, d, 0, 0, 0, 0, loc)
		tasks, err := repo.ListRange(ctx, start, start.AddDate(0, 0, 1))
		if err != nil {
			return nil, err
		}
		return filterTasks(tasks, isOpen), nil

	case "week":
		tasks, err := repo.ListRange(ctx, now, now.AddDate(0, 0, 7))
		if err != nil {
			return nil, err
		}
		return filterTasks(tasks, isOpen), nil

	case "overdue":
		return repo.ListOverdue(ctx, now)

	case "undated":
		all, err := repo.ListAll(ctx)
		if err != nil {
			return nil, err
		}
		return filterTasks(all, func(t domain.Task) bool {
			return t.Deadline == nil && isOpen(t)
		}), nil

	case "all":
		all, err := repo.ListAll(ctx)
		if err != nil {
			return nil, err
		}
		return filterTasks(all, isOpen), nil

	default:
		return nil, fmt.Errorf("unknown range %q; use today, week, overdue, undated or all", span)
	}
}

func filterTasks(tasks []domain.Task, keep func(domain.Task) bool) []domain.Task {
	out := make([]domain.Task, 0, len(tasks))
	for _, task := range tasks {
		if keep(task) {
			out = append(out, task)
		}
	}
	return out
}

func isOpen(t domain.Task) bool {
	return t.Status == domain.TaskPending || t.Status == domain.TaskInProgress
}

func taskToMap(t domain.Task, loc *time.Location) map[string]any {
	out := map[string]any{
		"id":     t.ID,
		"name":   t.Name,
		"status": string(t.Status),
	}
	if t.Deadline != nil {
		out["deadline"] = formatDeadline(t.Deadline, loc)
	}
	if t.Description != "" {
		out["description"] = t.Description
	}
	return out
}

// formatDeadline renders a stored (UTC) deadline in the user's location. The
// repository reads timestamps back in UTC, so formatting without .In(loc)
// would show the wrong wall clock to the model.
func formatDeadline(deadline *time.Time, loc *time.Location) any {
	if deadline == nil {
		return nil
	}
	return deadline.In(loc).Format("2006-01-02 15:04")
}

// parseDeadline resolves an optional deadline. An empty value means "no date".
func parseDeadline(value string, loc *time.Location) (*time.Time, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil, nil
	}

	for _, layout := range deadlineLayouts {
		t, err := time.ParseInLocation(layout, value, loc)
		if err == nil {
			return &t, nil
		}
	}
	return nil, fmt.Errorf("invalid deadline %q; use YYYY-MM-DD, YYYY-MM-DD HH:MM or RFC3339", value)
}

// parseTaskStatus accepts the stored form in any case.
func parseTaskStatus(value string) (domain.TaskStatus, error) {
	status := domain.TaskStatus(strings.ToUpper(strings.TrimSpace(value)))
	switch status {
	case domain.TaskPending, domain.TaskInProgress, domain.TaskDone, domain.TaskCancelled:
		return status, nil
	default:
		return "", fmt.Errorf("invalid status %q; use PENDING, IN_PROGRESS, DONE or CANCELLED", value)
	}
}

func stringArg(args map[string]any, key string) (string, bool) {
	raw, ok := args[key]
	if !ok {
		return "", false
	}
	value, ok := raw.(string)
	if !ok {
		return "", false
	}
	value = strings.TrimSpace(value)
	return value, value != ""
}

func int64Arg(args map[string]any, key string) (int64, bool) {
	raw, ok := args[key]
	if !ok {
		return 0, false
	}
	switch value := raw.(type) {
	case float64:
		return int64(value), true
	case int64:
		return value, true
	case int:
		return int64(value), true
	default:
		return 0, false
	}
}
