package scheduler

import (
	"testing"
	"time"

	"github.com/robfig/cron/v3"

	"github.com/carlospereira5/PersonalAssistant/internal/domain"
)

func newParser() cron.Parser {
	return cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow)
}

func TestIsDue(t *testing.T) {
	parser := newParser()
	now := time.Date(2026, 5, 14, 8, 0, 0, 0, time.UTC)

	tests := []struct {
		name    string
		routine domain.ScheduledRoutine
		now     time.Time
		want    bool
	}{
		{
			name: "never run, cron matches now",
			routine: domain.ScheduledRoutine{
				ID:       1,
				CronExpr: "0 8 * * *",
				Status:   "active",
			},
			now:  now,
			want: true,
		},
		{
			name: "never run, cron does not match now",
			routine: domain.ScheduledRoutine{
				ID:       2,
				CronExpr: "0 9 * * *",
				Status:   "active",
			},
			now:  now,
			want: false,
		},
		{
			name: "ran at scheduled time, next run in future",
			routine: domain.ScheduledRoutine{
				ID:        3,
				CronExpr:  "0 8 * * *",
				Status:    "active",
				LastRunAt: timePtr(time.Date(2026, 5, 14, 8, 0, 0, 0, time.UTC)),
			},
			now:  now.Add(30 * time.Second), // 30s later, same tick window
			want: false,
		},
		{
			name: "ran yesterday, next run is now",
			routine: domain.ScheduledRoutine{
				ID:        4,
				CronExpr:  "0 8 * * *",
				Status:    "active",
				LastRunAt: timePtr(time.Date(2026, 5, 13, 8, 0, 0, 0, time.UTC)),
			},
			now:  now,
			want: true,
		},
		{
			name: "paused, should not run",
			routine: domain.ScheduledRoutine{
				ID:       5,
				CronExpr: "0 8 * * *",
				Status:   "paused",
			},
			now:  now,
			want: true, // isDue doesn't check status — that's done in executeDue
		},
		{
			name: "never run, zero CreatedAt, cron already passed — fallback conservador",
			routine: domain.ScheduledRoutine{
				ID:       6,
				CronExpr: "0 8 * * *", // 08:00 daily
				Status:   "active",
				// CreatedAt es zero (rutina legacy migrada sin timestamp)
			},
			now:  time.Date(2026, 5, 14, 14, 0, 0, 0, time.UTC), // 14:00 — cron already passed
			want: false,                                         // fallback: CreatedAt zero → 1min window, no catch-up
		},
		{
			name: "never run, CreatedAt before cron, cron already passed — catch up!",
			routine: domain.ScheduledRoutine{
				ID:        7,
				CronExpr:  "0 8 * * *", // 08:00 daily
				Status:    "active",
				CreatedAt: time.Date(2026, 5, 14, 7, 0, 0, 0, time.UTC), // creada a las 07:00
			},
			now:  time.Date(2026, 5, 14, 14, 0, 0, 0, time.UTC), // 14:00 — cron already passed
			want: true,                                          // CreatedAt antes del cron → debe alcanzarse
		},
		{
			name: "never run, future cron time today",
			routine: domain.ScheduledRoutine{
				ID:       8,
				CronExpr: "0 16 * * *", // 16:00 daily
				Status:   "active",
			},
			now:  time.Date(2026, 5, 14, 14, 0, 0, 0, time.UTC), // 14:00 — cron is still ahead
			want: false,
		},
		{
			name: "never run, CreatedAt after cron time — no catch-up",
			routine: domain.ScheduledRoutine{
				ID:        9,
				CronExpr:  "0 8 * * *", // 08:00 daily
				Status:    "active",
				CreatedAt: time.Date(2026, 5, 14, 9, 0, 0, 0, time.UTC), // creada a las 09:00, DESPUES del cron
			},
			now:  time.Date(2026, 5, 14, 14, 0, 0, 0, time.UTC), // 14:00
			want: false,                                         // CreatedAt es despues del cron → no debe alcanzarse
		},
	}

	// We need a Module to call isDue. Create a minimal one.
	m := &Module{
		cronParser: parser,
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			schedule, err := m.cronParser.Parse(tt.routine.CronExpr)
			if err != nil {
				t.Fatalf("Parse() error = %v", err)
			}

			got := m.isDue(tt.routine, schedule, tt.now)
			if got != tt.want {
				t.Errorf("isDue() = %v, want %v", got, tt.want)
			}
		})
	}
}

func timePtr(t time.Time) *time.Time {
	return &t
}
