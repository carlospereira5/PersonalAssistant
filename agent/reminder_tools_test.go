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

// endsAtOf returns the instant each routine was scheduled for.
func endsAtOf(t *testing.T, repo *fakeRoutineRepo) []time.Time {
	t.Helper()
	out := make([]time.Time, len(repo.items))
	for i, rt := range repo.items {
		if rt.EndsAt == nil {
			t.Fatalf("routine %d has no ends_at", i)
		}
		out[i] = *rt.EndsAt
	}
	return out
}

func TestCreateReminderIncludesExactAndEarlier(t *testing.T) {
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

	// The exact time is always the last reminder; the rest come earlier,
	// at most one hour apart.
	want := []time.Time{
		time.Date(2026, 12, 11, 10, 0, 0, 0, loc),
		time.Date(2026, 12, 11, 11, 0, 0, 0, loc),
		time.Date(2026, 12, 11, 12, 0, 0, 0, loc),
	}
	wantCron := []string{"0 10 11 12 *", "0 11 11 12 *", "0 12 11 12 *"}
	got := endsAtOf(t, repo)
	for i := range want {
		if !got[i].Equal(want[i]) {
			t.Fatalf("routine %d ends_at = %v, want %v", i, got[i], want[i])
		}
		if repo.items[i].CronExpr != wantCron[i] {
			t.Fatalf("routine %d cron = %q, want %q", i, repo.items[i].CronExpr, wantCron[i])
		}
		if repo.items[i].Name != fmt.Sprintf("Ir al banco (%d/%d)", i+1, DefaultReminderCount) {
			t.Fatalf("routine %d name = %q", i, repo.items[i].Name)
		}
		if repo.items[i].Status != domain.RoutineActive {
			t.Fatalf("routine %d status = %q", i, repo.items[i].Status)
		}
	}
	if got := res["count"]; got != DefaultReminderCount {
		t.Fatalf("count = %v, want %d", got, DefaultReminderCount)
	}

	reminders := res["reminders"].([]map[string]any)
	if reminders[len(reminders)-1]["exact"] != true {
		t.Fatal("the exact reminder is not flagged")
	}
	if reminders[0]["exact"] != false {
		t.Fatal("an earlier reminder is flagged as exact")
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
	if repo.items[0].CronExpr != "0 11 11 12 *" || repo.items[1].CronExpr != "0 12 11 12 *" {
		t.Fatalf("crons = %q, %q", repo.items[0].CronExpr, repo.items[1].CronExpr)
	}
}

func TestCreateReminderNearTermSpreadsEvenly(t *testing.T) {
	loc := time.UTC
	now := time.Date(2026, 12, 10, 9, 0, 0, 0, loc)
	repo := &fakeRoutineRepo{}
	tool := reminderTool(t, repo, &fakeValidator{}, 20, loc, now)

	if _, err := tool.Run(context.Background(), map[string]any{
		"name": "Ver el arroz", "prompt": "p", "before": "2026-12-10 09:45",
	}); err != nil {
		t.Fatalf("run: %v", err)
	}
	want := []string{"15 9 10 12 *", "30 9 10 12 *", "45 9 10 12 *"}
	if len(repo.items) != len(want) {
		t.Fatalf("created %d routines, want %d", len(repo.items), len(want))
	}
	for i := range want {
		if repo.items[i].CronExpr != want[i] {
			t.Fatalf("routine %d cron = %q, want %q", i, repo.items[i].CronExpr, want[i])
		}
	}
}

func TestCreateReminderDegradesOnTightWindow(t *testing.T) {
	loc := time.UTC
	now := time.Date(2026, 12, 10, 9, 0, 0, 0, loc)
	repo := &fakeRoutineRepo{}
	tool := reminderTool(t, repo, &fakeValidator{}, 20, loc, now)

	// Two minutes to the target: only one earlier reminder fits, and the
	// exact one is still created instead of failing the request.
	if _, err := tool.Run(context.Background(), map[string]any{
		"name": "Comprar pan", "prompt": "p", "before": "2026-12-10 09:02", "times": 3,
	}); err != nil {
		t.Fatalf("run: %v", err)
	}
	want := []string{"1 9 10 12 *", "2 9 10 12 *"}
	if len(repo.items) != len(want) {
		t.Fatalf("created %d routines, want %d", len(repo.items), len(want))
	}
	for i := range want {
		if repo.items[i].CronExpr != want[i] {
			t.Fatalf("routine %d cron = %q, want %q", i, repo.items[i].CronExpr, want[i])
		}
	}
}

func TestCreateReminderTimesOneIsOnlyExact(t *testing.T) {
	loc := time.UTC
	now := time.Date(2026, 12, 10, 9, 0, 0, 0, loc)
	repo := &fakeRoutineRepo{}
	tool := reminderTool(t, repo, &fakeValidator{}, 20, loc, now)

	if _, err := tool.Run(context.Background(), map[string]any{
		"name": "x", "prompt": "p", "before": "2026-12-10 12:00", "times": 1,
	}); err != nil {
		t.Fatalf("run: %v", err)
	}
	if len(repo.items) != 1 {
		t.Fatalf("created %d routines, want 1", len(repo.items))
	}
	if repo.items[0].CronExpr != "0 12 10 12 *" {
		t.Fatalf("cron = %q", repo.items[0].CronExpr)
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

func TestCreateReminderRejectsTooClose(t *testing.T) {
	loc := time.UTC
	now := time.Date(2026, 12, 10, 9, 0, 30, 0, loc)
	repo := &fakeRoutineRepo{}
	tool := reminderTool(t, repo, &fakeValidator{}, 20, loc, now)

	// Fewer than one minute: the ticker could never fire it.
	if _, err := tool.Run(context.Background(), map[string]any{
		"name": "x", "prompt": "p", "before": "2026-12-10 09:00:40",
	}); err == nil {
		t.Fatal("expected a too-close time to fail")
	}
	if len(repo.items) != 0 {
		t.Fatal("too-close before stored routines")
	}
}

func TestCreateReminderHonorsLimit(t *testing.T) {
	loc := time.UTC
	now := time.Date(2026, 12, 10, 9, 0, 0, 0, loc)
	repo := &fakeRoutineRepo{items: []domain.Routine{{ID: 1, Name: "uno", Status: domain.RoutineActive}}, nextID: 1}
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

func TestCreateReminderRejectsTooMany(t *testing.T) {
	loc := time.UTC
	now := time.Date(2026, 12, 10, 9, 0, 0, 0, loc)
	repo := &fakeRoutineRepo{}
	tool := reminderTool(t, repo, &fakeValidator{}, 20, loc, now)

	if _, err := tool.Run(context.Background(), map[string]any{
		"name": "x", "prompt": "p", "before": "2026-12-11 12:00", "times": maxReminderCount + 1,
	}); err == nil {
		t.Fatal("expected an oversized count to fail")
	}
	if len(repo.items) != 0 {
		t.Fatalf("oversized count stored %d routines", len(repo.items))
	}
}
