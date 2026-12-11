// Package schedule decides when each tick runs and performs the startup
// catch-up. It owns the cron logic; the ticks own their behavior.
package schedule

import (
	"context"
	"errors"
	"fmt"
	"time"

	charm "github.com/charmbracelet/log"

	"github.com/carlospereira5/PersonalAssistant/internal/services/journal"
	"github.com/carlospereira5/PersonalAssistant/internal/services/proactive"
	"github.com/carlospereira5/PersonalAssistant/internal/services/routines"
)

const (
	// dailyCloseHour is when the diary is closed. The exact minute only
	// matters for the trigger; the window key is the local midnight.
	dailyCloseHour   = 23
	dailyCloseMinute = 59

	// graceMinutes covers a process that starts just after midnight: the last
	// minute of the previous day may have been missed, so the same close is
	// retried for the first minutes of the new day.
	graceMinutes = 5
)

// Hourly is the proactive tick.
type Hourly interface {
	Run(ctx context.Context, at time.Time) (proactive.Result, error)
}

// Daily is the diary close.
type Daily interface {
	Run(ctx context.Context, day time.Time) (journal.DailyResult, error)
}

// Weekly is the reconciliation.
type Weekly interface {
	Run(ctx context.Context, week time.Time) (journal.WeeklyResult, error)
}

// Routines is the per-minute routine tick and its startup catch-up.
type Routines interface {
	Run(ctx context.Context, at time.Time) (routines.TickResult, error)
	CatchUp(ctx context.Context, now time.Time) (routines.TickResult, error)
}

// Config wires the runner.
type Config struct {
	Hourly   Hourly
	Daily    Daily
	Weekly   Weekly
	Routines Routines
	Location *time.Location
	Now      func() time.Time
	Logger   *charm.Logger
}

// Runner maps wall-clock time to tick invocations.
type Runner struct {
	hourly   Hourly
	daily    Daily
	weekly   Weekly
	routines Routines
	loc      *time.Location
	now      func() time.Time
	logger   *charm.Logger
}

// CatchUpResult reports what the startup recovery did.
type CatchUpResult struct {
	Hourly   proactive.Result
	Routines routines.TickResult
	Daily    journal.DailyResult
	Weekly   *journal.WeeklyResult
}

// New validates the wiring.
func New(cfg Config) (*Runner, error) {
	switch {
	case cfg.Hourly == nil:
		return nil, fmt.Errorf("schedule: Hourly is required")
	case cfg.Daily == nil:
		return nil, fmt.Errorf("schedule: Daily is required")
	case cfg.Weekly == nil:
		return nil, fmt.Errorf("schedule: Weekly is required")
	case cfg.Routines == nil:
		return nil, fmt.Errorf("schedule: Routines is required")
	case cfg.Location == nil:
		return nil, fmt.Errorf("schedule: Location is required")
	}

	now := cfg.Now
	if now == nil {
		now = time.Now
	}
	logger := cfg.Logger
	if logger == nil {
		logger = charm.Default()
	}

	return &Runner{
		hourly:   cfg.Hourly,
		daily:    cfg.Daily,
		weekly:   cfg.Weekly,
		routines: cfg.Routines,
		loc:      cfg.Location,
		now:      now,
		logger:   logger.WithPrefix("Schedule"),
	}, nil
}

// Tick runs whatever is due at the current instant. The hourly tick is called
// every time; the service itself rejects hours outside the window.
func (r *Runner) Tick(ctx context.Context) error {
	now := r.now().In(r.loc)
	var errs []error

	if _, err := r.hourly.Run(ctx, now); err != nil {
		errs = append(errs, fmt.Errorf("hourly: %w", err))
	}

	// Las rutinas se evalúan cada minuto: su rail (cron) decide si disparan,
	// no el reloj de este runner.
	if _, err := r.routines.Run(ctx, now); err != nil {
		errs = append(errs, fmt.Errorf("routines: %w", err))
	}

	if day, due := dailyTarget(now); due {
		if _, err := r.daily.Run(ctx, day); err != nil {
			errs = append(errs, fmt.Errorf("daily: %w", err))
		}

		if now.Weekday() == time.Sunday || (now.Weekday() == time.Monday && now.Hour() == 0) {
			if _, err := r.weekly.Run(ctx, day); err != nil {
				errs = append(errs, fmt.Errorf("weekly: %w", err))
			}
		}
	}

	return errors.Join(errs...)
}

// CatchUp recovers from downtime at startup.
//
// The hourly tick runs once for the current window, never once per missed
// hour: three missed evaluations must not become three messages. The diary
// closes yesterday, which is the only day that can be complete but unclosed.
// The reconciliation runs the previous week when the process starts on a
// Monday, because that is the first moment the missed Sunday close is final.
func (r *Runner) CatchUp(ctx context.Context) (CatchUpResult, error) {
	now := r.now().In(r.loc)
	var result CatchUpResult
	var errs []error

	// A failing proactive tick must not block the diary or the report.
	hourly, err := r.hourly.Run(ctx, now)
	result.Hourly = hourly
	if err != nil {
		r.logger.Error("Hourly catch-up failed", "error", err)
		errs = append(errs, fmt.Errorf("hourly: %w", err))
	}

	// Rutinas: a lo sumo una ejecución por rutina para la última ventana
	// perdida, nunca una por minuto de caída.
	routineResult, err := r.routines.CatchUp(ctx, now)
	result.Routines = routineResult
	if err != nil {
		r.logger.Error("Routines catch-up failed", "error", err)
		errs = append(errs, fmt.Errorf("routines: %w", err))
	}

	if err := r.catchUpDaily(ctx, now, &result); err != nil {
		errs = append(errs, err)
	}
	if err := r.catchUpWeekly(ctx, now, &result); err != nil {
		errs = append(errs, err)
	}

	return result, errors.Join(errs...)
}

func (r *Runner) catchUpDaily(ctx context.Context, now time.Time, result *CatchUpResult) error {
	daily, err := r.daily.Run(ctx, now.AddDate(0, 0, -1))
	result.Daily = daily
	if err != nil {
		r.logger.Error("Daily catch-up failed", "error", err)
		return fmt.Errorf("daily: %w", err)
	}
	return nil
}

func (r *Runner) catchUpWeekly(ctx context.Context, now time.Time, result *CatchUpResult) error {
	if now.Weekday() != time.Monday {
		return nil
	}
	weekly, err := r.weekly.Run(ctx, now.AddDate(0, 0, -1))
	result.Weekly = &weekly
	if err != nil {
		r.logger.Error("Weekly catch-up failed", "error", err)
		return fmt.Errorf("weekly: %w", err)
	}
	return nil
}

// dailyTarget returns the day that must be closed at now, if any. The final
// minute of the day is the normal trigger; the first minutes of the next day
// cover a ticker that started a moment too late.
func dailyTarget(now time.Time) (time.Time, bool) {
	switch {
	case now.Hour() == dailyCloseHour && now.Minute() >= dailyCloseMinute:
		return now, true
	case now.Hour() == 0 && now.Minute() <= graceMinutes:
		return now.AddDate(0, 0, -1), true
	default:
		return time.Time{}, false
	}
}
