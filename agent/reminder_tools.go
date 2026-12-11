package agent

import (
	"context"
	"fmt"
	"time"

	"github.com/carlospereira5/PersonalAssistant/agent/llm"
	"github.com/carlospereira5/PersonalAssistant/internal/domain"
)

// ToolCreateReminder expands "remind me N times before HH:MM" into N one-shot
// routines. The count is enforced here, not by the model: the same request
// always yields the same number of reminders.
const ToolCreateReminder = "create_reminder"

const (
	// DefaultReminderCount is the minimum number of reminders created when the
	// user asks to be reminded before a time but does not give a count.
	DefaultReminderCount = 3
	// minReminderGap keeps several reminders from collapsing into a burst when
	// the remaining time before the target is short.
	minReminderGap = 15 * time.Minute
	// maxReminderGap spreads reminders at most one hour apart, so they land
	// close to the target instead of right after the request.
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
				Description: "Creates several one-shot reminders before a given local time. Use it whenever " +
					"the user asks to be reminded before an hour, or asks for a number of reminders. It " +
					"creates exactly `times` one-shot routines (default 3, the minimum), spaced up to one " +
					"hour apart and at least 15 minutes apart, all strictly before `before`. Each reminder " +
					"fires once and never repeats. Prefer it over create_routine for a one-off reminder.",
				Parameters: []llm.ParamDef{
					{Name: "name", Type: "string", Description: "Short title shared by the reminders"},
					{Name: "prompt", Type: "string", Description: "What each reminder should say"},
					{Name: "before", Type: "string", Description: "Local deadline the reminders must precede, " +
						"as 'YYYY-MM-DD HH:MM' (or RFC3339)"},
					{Name: "times", Type: "integer", Description: "How many reminders to create. Optional, " +
						"default 3"},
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

				if limit > 0 {
					count, err := repo.Count(ctx)
					if err != nil {
						return nil, fmt.Errorf("count routines: %w", err)
					}
					if count+int(times) > limit {
						return nil, fmt.Errorf("routine limit reached: %d existing + %d reminders > %d",
							count, times, limit)
					}
				}

				step, err := reminderStep(*before, at, int(times))
				if err != nil {
					return nil, err
				}

				// Validate every cron before writing anything, so a bad
				// expansion never leaves a partial set behind.
				instants := make([]time.Time, 0, times)
				for i := int(times); i >= 1; i-- {
					inst := before.Add(-time.Duration(i) * step)
					cronExpr := fmt.Sprintf("%d %d %d %d *",
						inst.Minute(), inst.Hour(), inst.Day(), int(inst.Month()))
					if err := validator.Validate(cronExpr, at); err != nil {
						return nil, fmt.Errorf("reminder %d: %w", i, err)
					}
					instants = append(instants, inst)
				}

				created := make([]map[string]any, 0, times)
				for i, inst := range instants {
					endsAt := inst
					id, err := repo.Insert(ctx, domain.Routine{
						Name:      fmt.Sprintf("%s (%d/%d)", name, i+1, times),
						CronExpr:  fmt.Sprintf("%d %d %d %d *", inst.Minute(), inst.Hour(), inst.Day(), int(inst.Month())),
						Prompt:    prompt,
						Status:    domain.RoutineActive,
						CreatedAt: at,
						EndsAt:    &endsAt,
					})
					if err != nil {
						return nil, fmt.Errorf("create reminder %d: %w", i+1, err)
					}
					created = append(created, map[string]any{
						"id":   id,
						"at":   inst.In(loc).Format("2006-01-02 15:04"),
						"cron": fmt.Sprintf("%d %d %d %d *", inst.Minute(), inst.Hour(), inst.Day(), int(inst.Month())),
					})
				}

				return map[string]any{
					"count":     int(times),
					"before":    before.In(loc).Format("2006-01-02 15:04"),
					"reminders": created,
				}, nil
			},
		},
	}
}

// reminderStep decides the spacing between reminders. It never exceeds one
// hour and never goes below the minimum gap; when the remaining time cannot
// fit the requested count, it fails instead of silently creating fewer.
func reminderStep(before, now time.Time, times int) (time.Duration, error) {
	span := before.Sub(now)
	if span <= 0 {
		return 0, fmt.Errorf("before must be in the future")
	}
	// Leave one step of margin before the deadline and one after now, so
	// every reminder is strictly before `before` and strictly after `now`.
	step := span / time.Duration(times+1)
	if step > maxReminderGap {
		step = maxReminderGap
	}
	step = step.Truncate(time.Minute)
	if step < minReminderGap {
		return 0, fmt.Errorf("not enough time before %s for %d reminders with at least %s between them",
			before.Format("2006-01-02 15:04"), times, minReminderGap)
	}
	return step, nil
}
