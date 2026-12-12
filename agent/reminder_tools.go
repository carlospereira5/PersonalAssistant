package agent

import (
	"context"
	"fmt"
	"time"

	"github.com/carlospereira5/PersonalAssistant/agent/llm"
	"github.com/carlospereira5/PersonalAssistant/internal/domain"
)

// ToolCreateReminder expands "remind me at HH:MM" into a one-shot reminder at
// that exact instant plus earlier reminders before it. The count is enforced
// here, not by the model: the same request always yields the same schedule.
const ToolCreateReminder = "create_reminder"

const (
	// DefaultReminderCount is the total number of reminders (the exact one plus
	// the earlier ones) used when the user does not ask for a count.
	DefaultReminderCount = 3
	// maxReminderCount caps one request: more is spam, not a reminder.
	maxReminderCount = 10
	// minReminderGap is the smallest separation between two reminders. The
	// routine tick resolves one minute, so anything shorter would collide.
	minReminderGap = time.Minute
	// maxReminderGap spreads the earlier reminders at most one hour apart, so
	// they land close to the target instead of right after the request.
	maxReminderGap = time.Hour
)

// NewReminderTool builds the multi-reminder capability. Each reminder is a
// one-shot routine (cron + ends_at at the same instant), so the existing rail,
// ledger and delivery path apply unchanged.
func NewReminderTool(repo domain.RoutineRepository, validator ScheduleValidator, limit int, loc *time.Location, now func() time.Time) []Tool {
	if now == nil {
		now = time.Now
	}
	if loc == nil {
		loc = time.Local
	}

	return []Tool{
		{
			Definition: llm.ToolDef{
				Name: ToolCreateReminder,
				Description: "Creates one-shot reminders for a local time. Always includes a reminder at the " +
					"exact time the user asked for, plus earlier ones so the user hears it more than once. " +
					"The earlier reminders are spaced up to one hour apart; when the window is short the tool " +
					"adds fewer of them instead of failing. Each reminder fires once and never repeats. " +
					"Pass `times` only when the user asks for a number; otherwise leave it out. " +
					"Prefer it over create_routine for a one-off reminder.",
				Parameters: []llm.ParamDef{
					{Name: "name", Type: "string", Description: "Short title shared by the reminders"},
					{Name: "prompt", Type: "string", Description: "What each reminder should say"},
					{Name: "before", Type: "string", Description: "Local time of the reminder the user asked " +
						"for, as 'YYYY-MM-DD HH:MM' (or RFC3339)"},
					{Name: "times", Type: "integer", Description: "Total reminders to create, including the " +
						"exact one. Optional, default 3"},
				},
				Required: []string{"name", "prompt", "before"},
			},
			Run: func(ctx context.Context, args map[string]any) (map[string]any, error) {
				name, ok := stringArg(args, "name")
				if !ok {
					return nil, fmt.Errorf("name is required")
				}
				prompt, ok := stringArg(args, "prompt")
				if !ok {
					return nil, fmt.Errorf("prompt is required")
				}
				rawBefore, ok := stringArg(args, "before")
				if !ok {
					return nil, fmt.Errorf("before is required")
				}
				if validator == nil {
					return nil, fmt.Errorf("routine scheduling is not available")
				}

				before, err := parseDeadline(rawBefore, loc)
				if err != nil {
					return nil, fmt.Errorf("before: %w", err)
				}
				if before == nil {
					return nil, fmt.Errorf("before is required")
				}

				at := now()
				if !before.After(at) {
					return nil, fmt.Errorf("before must be in the future")
				}

				times := int64(DefaultReminderCount)
				if raw, ok := int64Arg(args, "times"); ok {
					if raw < 1 {
						return nil, fmt.Errorf("times must be at least 1")
					}
					times = raw
				}
				if times > maxReminderCount {
					return nil, fmt.Errorf("times must be at most %d", maxReminderCount)
				}

				instants, err := reminderInstants(*before, at, int(times))
				if err != nil {
					return nil, err
				}

				if limit > 0 {
					count, err := repo.CountLive(ctx, at)
					if err != nil {
						return nil, fmt.Errorf("count routines: %w", err)
					}
					if count+len(instants) > limit {
						return nil, fmt.Errorf("routine limit reached: %d existing + %d reminders > %d",
							count, len(instants), limit)
					}
				}

				// Validate every cron before writing anything, so a bad
				// expansion never leaves a partial set behind.
				for i, inst := range instants {
					if err := validator.Validate(cronFor(inst), at); err != nil {
						return nil, fmt.Errorf("reminder %d: %w", i+1, err)
					}
				}

				created := make([]map[string]any, 0, len(instants))
				exact := instants[len(instants)-1]
				for i, inst := range instants {
					endsAt := inst
					id, err := repo.Insert(ctx, domain.Routine{
						Name:      fmt.Sprintf("%s (%d/%d)", name, i+1, len(instants)),
						CronExpr:  cronFor(inst),
						Prompt:    prompt,
						Status:    domain.RoutineActive,
						CreatedAt: at,
						EndsAt:    &endsAt,
					})
					if err != nil {
						return nil, fmt.Errorf("create reminder %d: %w", i+1, err)
					}
					created = append(created, map[string]any{
						"id":    id,
						"at":    inst.In(loc).Format("2006-01-02 15:04"),
						"cron":  cronFor(inst),
						"exact": inst.Equal(exact),
					})
				}

				return map[string]any{
					"count":     len(created),
					"exact":     before.In(loc).Format("2006-01-02 15:04"),
					"reminders": created,
				}, nil
			},
		},
	}
}

// reminderInstants returns the instants for a reminder request: always the
// exact deadline plus as many earlier reminders as fit, evenly spaced. It
// degrades the count instead of failing when the window is short, because the
// exact reminder is the one the user actually asked for.
func reminderInstants(before, now time.Time, total int) ([]time.Time, error) {
	exact := before.Truncate(time.Minute)
	base := now.Truncate(time.Minute)
	span := exact.Sub(base)
	if span < minReminderGap {
		return nil, fmt.Errorf("the time is too close: it must be at least %s in the future", minReminderGap)
	}

	extras := total - 1
	if maxExtras := int(span/minReminderGap) - 1; extras > maxExtras {
		extras = maxExtras
	}
	if extras < 0 {
		extras = 0
	}

	// Spread the earlier reminders evenly between now and the exact time,
	// never more than one hour apart.
	step := time.Duration(0)
	if extras > 0 {
		step = span / time.Duration(extras+1)
		if step > maxReminderGap {
			step = maxReminderGap
		}
		step = step.Truncate(time.Minute)
		if step < minReminderGap {
			step = minReminderGap
		}
	}

	instants := make([]time.Time, 0, extras+1)
	for i := extras; i >= 1; i-- {
		instants = append(instants, exact.Add(-time.Duration(i)*step))
	}
	return append(instants, exact), nil
}

// cronFor renders a one-shot instant as a cron that fires on that date and
// minute. The routine ends_at makes sure it never repeats next year.
func cronFor(inst time.Time) string {
	return fmt.Sprintf("%d %d %d %d *", inst.Minute(), inst.Hour(), inst.Day(), int(inst.Month()))
}
