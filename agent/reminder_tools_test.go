package agent

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/carlospereira5/PersonalAssistant/internal/domain"
)

func reminderTool(t *testing.T, repo domain.RoutineRepository, v ScheduleValidator, limit int, loc *time.Location, now time.Time) Tool {
	t.Helper()
	tools := NewReminderTool(repo, v, limit, loc, func() time.Time { return now })
	if len(tools) != 1 {
		t.Fatalf("NewReminderTool returned %d tools, want 1", len(tools))
	}
	return tools[0]
}

func TestCreateReminderExpandsToOneShots(t *testing.T) {
	loc := time.UTC
	now := time.Date(2026, 12, 10, 9, 0, 0, 0, loc)
	repo := &fakeRoutineRepo{}
	tool := reminderTool(t, repo, &fakeValidator{}, 20, loc, now)

	res, err := tool.Run(context.Background(), map[string]any{
		"name": "Ir al banco", "prompt": "recordatorio", "before": "2026-12-11 12:00",
	})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if len(repo.items) != DefaultReminderCount {
		t.Fatalf("created %d routines, want %d", len(repo.items), DefaultReminderCount)
	}

	want := []time.Time{
		time.Date(2026, 12, 11, 9, 0, 0, 0, loc),
		time.Date(2026, 12, 11, 10, 0, 0, 0, loc),
		time.Date(2026, 12, 11, 11, 0, 0, 0, loc),
	}
	for i, rt := range repo.items {
		if rt.CronExpr != fmt.Sprintf("0 %d 11 12 *", 9+i) {
			t.Fatalf("routine %d cron = %q", i, rt.CronExpr)
		}
		if rt.EndsAt == nil || !rt.EndsAt.Equal(want[i]) {
			t.Fatalf("routine %d ends_at = %v, want %v", i, rt.EndsAt, want[i])
		}
		if rt.Name != fmt.Sprintf("Ir al banco (%d/%d)", i+1, DefaultReminderCount) {
			t.Fatalf("routine %d name = %q", i, rt.Name)
		}
		if rt.Status != domain.RoutineActive {
			t.Fatalf("routine %d status = %q", i, rt.Status)
		}
	}
	if res["count"] != DefaultReminderCount {
		t.Fatalf("count = %v, want %d", res["count"], DefaultReminderCount)
	}
}

func TestCreateReminderHonorsTimes(t *testing.T) {
	loc := time.UTC
	now := time.Date(2026, 12, 10, 9, 0, 0, 0, loc)
	repo := &fakeRoutineRepo{}
	tool := reminderTool(t, repo, &fakeValidator{}, 20, loc, now)

	if _, err := tool.Run(context.Background(), map[string]any{
		"name": "Ir al banco", "prompt": "p", "before": "2026-12-11 12:00", "times": 2,
	}); err != nil {
		t.Fatalf("run: %v", err)
	}
	if len(repo.items) != 2 {
		t.Fatalf("created %d routines, want 2", len(repo.items))
	}
	if repo.items[0].CronExpr != "0 10 11 12 *" || repo.items[1].CronExpr != "0 11 11 12 *" {
		t.Fatalf("crons = %q, %q", repo.items[0].CronExpr, repo.items[1].CronExpr)
	}
}

func TestCreateReminderFailsWhenTimeDoesNotFit(t *testing.T) {
	loc := time.UTC
	now := time.Date(2026, 12, 10, 9, 0, 0, 0, loc)
	repo := &fakeRoutineRepo{}
	tool := reminderTool(t, repo, &fakeValidator{}, 20, loc, now)

	if _, err := tool.Run(context.Background(), map[string]any{
		"name": "x", "prompt": "p", "before": "2026-12-10 09:30", "times": 3,
	}); err == nil {
		t.Fatal("expected a too-tight window to fail")
	}
	if len(repo.items) != 0 {
		t.Fatalf("created %d routines on failure", len(repo.items))
	}
}

func TestCreateReminderRejectsPastBefore(t *testing.T) {
	loc := time.UTC
	now := time.Date(2026, 12, 10, 9, 0, 0, 0, loc)
	repo := &fakeRoutineRepo{}
	tool := reminderTool(t, repo, &fakeValidator{}, 20, loc, now)

	if _, err := tool.Run(context.Background(), map[string]any{
		"name": "x", "prompt": "p", "before": "2026-12-10 08:00",
	}); err == nil {
		t.Fatal("expected a past before to fail")
	}
	if len(repo.items) != 0 {
		t.Fatal("past before stored routines")
	}
}

func TestCreateReminderHonorsLimit(t *testing.T) {
	loc := time.UTC
	now := time.Date(2026, 12, 10, 9, 0, 0, 0, loc)
	repo := &fakeRoutineRepo{items: []domain.Routine{{ID: 1, Name: "uno"}}, nextID: 1}
	tool := reminderTool(t, repo, &fakeValidator{}, 3, loc, now)

	if _, err := tool.Run(context.Background(), map[string]any{
		"name": "x", "prompt": "p", "before": "2026-12-11 12:00", "times": 3,
	}); err == nil {
		t.Fatal("expected the routine limit to reject the expansion")
	}
	if len(repo.items) != 1 {
		t.Fatalf("items = %d, want the existing one untouched", len(repo.items))
	}
}
