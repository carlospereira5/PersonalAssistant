package agent

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/carlospereira5/PersonalAssistant/agent/llm"
	"github.com/carlospereira5/PersonalAssistant/internal/domain"
)

// Routine tool names. They are stable identifiers referenced by the specs.
const (
	ToolCreateRoutine = "create_routine"
	ToolListRoutines  = "list_routines"
	ToolDeleteRoutine = "delete_routine"
)

// ScheduleValidator checks a cron expression against the rail before it is
// stored. It is an interface so this capability never imports the routines
// service: main wires the concrete service in (dependency inversion).
type ScheduleValidator interface {
	Validate(expr string, from time.Time) error
}

// NewRoutineTools builds the routine capability: create, list, delete. limit
// caps how many routines the user may keep at once (<=0 means no cap).
//
// Routines are the fifth write path: only the user creates them, through this
// reactive tool. A tick never creates or deletes a routine.
func NewRoutineTools(repo domain.RoutineRepository, validator ScheduleValidator, limit int, now func() time.Time) []Tool {
	if now == nil {
		now = time.Now
	}

	return []Tool{
		{
			Definition: llm.ToolDef{
				Name: ToolCreateRoutine,
				Description: "Creates a recurring routine: a stored instruction the assistant runs on a cron " +
					"schedule and delivers to the user. The cron uses the user's local time and standard " +
					"5-field syntax (minute hour day-of-month month day-of-week). The minimum gap is one " +
					"hour; sub-hourly expressions are rejected. Examples: '0 9 * * *' (daily 09:00), " +
					"'0 8 * * 1-5' (weekdays 08:00). Set ends_at to stop the routine after its last allowed " +
					"instant: a one-off reminder is a cron that matches the target minute plus ends_at at " +
					"that same instant (RFC3339).",
				Parameters: []llm.ParamDef{
					{Name: "name", Type: "string", Description: "Short routine title"},
					{Name: "prompt", Type: "string", Description: "What to produce each time it fires"},
					{Name: "cron", Type: "string", Description: "Standard 5-field cron in local time"},
					{Name: "ends_at", Type: "string", Description: "Optional last instant the routine may " +
						"fire, inclusive, as RFC3339 with offset (e.g. 2026-12-11T09:00:00-03:00). Omit for " +
						"a routine that repeats forever."},
				},
				Required: []string{"name", "prompt", "cron"},
			},
			Run: func(ctx context.Context, args map[string]any) (map[string]any, error) {
				name, ok := stringArg(args, "name")
				if !ok || strings.TrimSpace(name) == "" {
					return nil, fmt.Errorf("name is required")
				}
				prompt, ok := stringArg(args, "prompt")
				if !ok || strings.TrimSpace(prompt) == "" {
					return nil, fmt.Errorf("prompt is required")
				}
				cronExpr, ok := stringArg(args, "cron")
				if !ok || strings.TrimSpace(cronExpr) == "" {
					return nil, fmt.Errorf("cron is required")
				}
				if validator == nil {
					return nil, fmt.Errorf("routine scheduling is not available")
				}
				at := now()
				if err := validator.Validate(cronExpr, at); err != nil {
					return nil, err
				}

				var endsAt *time.Time
				if raw, ok := stringArg(args, "ends_at"); ok && strings.TrimSpace(raw) != "" {
					parsed, err := time.Parse(time.RFC3339, strings.TrimSpace(raw))
					if err != nil {
						return nil, fmt.Errorf("invalid ends_at %q; use RFC3339 with offset", raw)
					}
					if !parsed.After(at) {
						return nil, fmt.Errorf("ends_at must be in the future")
					}
					endsAt = &parsed
				}

				count, err := repo.CountLive(ctx, at)
				if err != nil {
					return nil, fmt.Errorf("count routines: %w", err)
				}
				if limit > 0 && count >= limit {
					return nil, fmt.Errorf("routine limit reached (%d); delete one before creating another", limit)
				}

				id, err := repo.Insert(ctx, domain.Routine{
					Name:      name,
					CronExpr:  cronExpr,
					Prompt:    prompt,
					Status:    domain.RoutineActive,
					CreatedAt: at,
					EndsAt:    endsAt,
				})
				if err != nil {
					return nil, fmt.Errorf("create routine: %w", err)
				}
				out := map[string]any{
					"id":     id,
					"name":   name,
					"cron":   cronExpr,
					"status": string(domain.RoutineActive),
				}
				if endsAt != nil {
					out["ends_at"] = endsAt.UTC().Format(time.RFC3339)
				}
				return out, nil
			},
		},
		{
			Definition: llm.ToolDef{
				Name: ToolListRoutines,
				Description: "Lists the routines the user has created, with their schedule, last run and " +
					"last error. Use it before creating or deleting one to avoid duplicates. Expired " +
					"one-shots stay listed with expired=true and do not count toward the limit.",
				Parameters: []llm.ParamDef{},
			},
			Run: func(ctx context.Context, args map[string]any) (map[string]any, error) {
				routines, err := repo.List(ctx)
				if err != nil {
					return nil, fmt.Errorf("list routines: %w", err)
				}
				at := now()
				out := make([]map[string]any, 0, len(routines))
				for _, rt := range routines {
					out = append(out, routineToMap(rt, at))
				}
				return map[string]any{"count": len(out), "routines": out}, nil
			},
		},
		{
			Definition: llm.ToolDef{
				Name:        ToolDeleteRoutine,
				Description: "Deletes a routine by id. Its run ledger is removed with it. Returns deleted=true.",
				Parameters: []llm.ParamDef{
					{Name: "id", Type: "integer", Description: "Routine id"},
				},
				Required: []string{"id"},
			},
			Run: func(ctx context.Context, args map[string]any) (map[string]any, error) {
				id, ok := int64Arg(args, "id")
				if !ok {
					return nil, fmt.Errorf("id is required and must be an integer")
				}
				if err := repo.Delete(ctx, id); err != nil {
					return nil, fmt.Errorf("delete routine %d: %w", id, err)
				}
				return map[string]any{"id": id, "deleted": true}, nil
			},
		},
	}
}

func routineToMap(rt domain.Routine, now time.Time) map[string]any {
	out := map[string]any{
		"id":      rt.ID,
		"name":    rt.Name,
		"cron":    rt.CronExpr,
		"prompt":  rt.Prompt,
		"status":  string(rt.Status),
		"expired": rt.EndsAt != nil && now.After(*rt.EndsAt),
	}
	if rt.LastRunAt != nil {
		out["last_run_at"] = rt.LastRunAt.UTC().Format(time.RFC3339)
	}
	if rt.EndsAt != nil {
		out["ends_at"] = rt.EndsAt.UTC().Format(time.RFC3339)
	}
	if rt.LastError != "" {
		out["last_error"] = rt.LastError
	}
	return out
}
