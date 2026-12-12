package agent

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/carlospereira5/PersonalAssistant/agent/llm"
	"github.com/carlospereira5/PersonalAssistant/internal/domain"
)

type fakeRoutineRepo struct {
	items  []domain.Routine
	nextID int64
}

func (f *fakeRoutineRepo) Insert(_ context.Context, rt domain.Routine) (int64, error) {
	f.nextID++
	rt.ID = f.nextID
	f.items = append(f.items, rt)
	return rt.ID, nil
}

func (f *fakeRoutineRepo) ListActive(context.Context) ([]domain.Routine, error) { return f.items, nil }
func (f *fakeRoutineRepo) List(context.Context) ([]domain.Routine, error)       { return f.items, nil }

func (f *fakeRoutineRepo) Delete(_ context.Context, id int64) error {
	out := f.items[:0]
	for _, rt := range f.items {
		if rt.ID != id {
			out = append(out, rt)
		}
	}
	f.items = out
	return nil
}

func (f *fakeRoutineRepo) CountLive(_ context.Context, now time.Time) (int, error) {
	n := 0
	for _, rt := range f.items {
		if rt.Status != domain.RoutineActive {
			continue
		}
		if rt.EndsAt != nil && now.After(*rt.EndsAt) {
			continue
		}
		n++
	}
	return n, nil
}

func (f *fakeRoutineRepo) Claim(context.Context, int64, time.Time) (bool, error)   { return false, nil }
func (f *fakeRoutineRepo) MarkDone(context.Context, int64, time.Time, int64) error { return nil }
func (f *fakeRoutineRepo) MarkFailed(context.Context, int64, time.Time, string) error {
	return nil
}
func (f *fakeRoutineRepo) LastWindow(context.Context, int64) (*time.Time, error) { return nil, nil }

type fakeValidator struct {
	err error
	got string
}

func (f *fakeValidator) Validate(expr string, _ time.Time) error {
	f.got = expr
	return f.err
}

func routineTools(t *testing.T, repo domain.RoutineRepository, v ScheduleValidator, limit int) *Tools {
	t.Helper()
	now := func() time.Time { return time.Date(2026, 3, 10, 9, 0, 0, 0, time.UTC) }
	registry, err := NewTools(NewRoutineTools(repo, v, limit, now)...)
	if err != nil {
		t.Fatalf("NewTools: %v", err)
	}
	return registry
}

func TestCreateRoutineValidatesAndInserts(t *testing.T) {
	repo := &fakeRoutineRepo{}
	v := &fakeValidator{}
	registry := routineTools(t, repo, v, 20)

	res := registry.Execute(context.Background(), llm.ToolCall{
		Name: ToolCreateRoutine,
		Args: map[string]any{"name": "desayunos", "prompt": "recomendaciones", "cron": "0 9 * * *"},
	})
	if _, failed := res["error"]; failed {
		t.Fatalf("unexpected error: %v", res["error"])
	}
	if v.got != "0 9 * * *" {
		t.Fatalf("validator saw %q", v.got)
	}
	if len(repo.items) != 1 {
		t.Fatalf("inserted %d routines", len(repo.items))
	}
	if repo.items[0].Status != domain.RoutineActive {
		t.Fatalf("status = %q", repo.items[0].Status)
	}
	if res["id"] == nil {
		t.Fatal("missing id in result")
	}
}

func TestCreateRoutineRejectsInvalidCron(t *testing.T) {
	repo := &fakeRoutineRepo{}
	v := &fakeValidator{err: errors.New("cron fires more than once per hour")}
	registry := routineTools(t, repo, v, 20)

	res := registry.Execute(context.Background(), llm.ToolCall{
		Name: ToolCreateRoutine,
		Args: map[string]any{"name": "x", "prompt": "y", "cron": "*/15 * * * *"},
	})
	if _, failed := res["error"]; !failed {
		t.Fatal("expected the invalid cron to be rejected")
	}
	if len(repo.items) != 0 {
		t.Fatal("invalid cron must not be stored")
	}
}

func TestCreateRoutineEnforcesLimit(t *testing.T) {
	repo := &fakeRoutineRepo{items: []domain.Routine{{ID: 1, Name: "uno", Status: domain.RoutineActive}}, nextID: 1}
	registry := routineTools(t, repo, &fakeValidator{}, 1)

	res := registry.Execute(context.Background(), llm.ToolCall{
		Name: ToolCreateRoutine,
		Args: map[string]any{"name": "dos", "prompt": "y", "cron": "0 9 * * *"},
	})
	if _, failed := res["error"]; !failed {
		t.Fatal("expected the limit to reject the routine")
	}
	if len(repo.items) != 1 {
		t.Fatalf("routine was inserted despite the limit: %d", len(repo.items))
	}
}

func TestCreateRoutineRequiresFields(t *testing.T) {
	registry := routineTools(t, &fakeRoutineRepo{}, &fakeValidator{}, 20)

	for _, args := range []map[string]any{
		{"prompt": "y", "cron": "0 9 * * *"},
		{"name": "x", "cron": "0 9 * * *"},
		{"name": "x", "prompt": "y"},
	} {
		res := registry.Execute(context.Background(), llm.ToolCall{Name: ToolCreateRoutine, Args: args})
		if _, failed := res["error"]; !failed {
			t.Fatalf("expected a field error for %v", args)
		}
	}
}

func TestListRoutinesReturnsStored(t *testing.T) {
	repo := &fakeRoutineRepo{items: []domain.Routine{{ID: 1, Name: "uno", CronExpr: "0 9 * * *"}}, nextID: 1}
	registry := routineTools(t, repo, &fakeValidator{}, 20)

	res := registry.Execute(context.Background(), llm.ToolCall{Name: ToolListRoutines, Args: map[string]any{}})
	if _, failed := res["error"]; failed {
		t.Fatalf("unexpected error: %v", res["error"])
	}
	if res["count"] != 1 {
		t.Fatalf("count = %v", res["count"])
	}
}

func TestDeleteRoutineRequiresIDAndRemoves(t *testing.T) {
	repo := &fakeRoutineRepo{items: []domain.Routine{{ID: 7, Name: "uno"}}, nextID: 7}
	registry := routineTools(t, repo, &fakeValidator{}, 20)

	if res := registry.Execute(context.Background(), llm.ToolCall{Name: ToolDeleteRoutine, Args: map[string]any{}}); res["error"] == nil {
		t.Fatal("expected id to be required")
	}

	res := registry.Execute(context.Background(), llm.ToolCall{Name: ToolDeleteRoutine, Args: map[string]any{"id": 7}})
	if _, failed := res["error"]; failed {
		t.Fatalf("unexpected error: %v", res["error"])
	}
	if res["deleted"] != true {
		t.Fatalf("deleted = %v", res["deleted"])
	}
	if len(repo.items) != 0 {
		t.Fatalf("routine was not removed: %d", len(repo.items))
	}
}

func TestCreateRoutineStoresEndsAt(t *testing.T) {
	repo := &fakeRoutineRepo{}
	registry := routineTools(t, repo, &fakeValidator{}, 20)

	res := registry.Execute(context.Background(), llm.ToolCall{
		Name: ToolCreateRoutine,
		Args: map[string]any{
			"name": "one-off", "prompt": "recordatorio", "cron": "0 9 11 12 *",
			"ends_at": "2026-03-10T10:00:00Z",
		},
	})
	if _, failed := res["error"]; failed {
		t.Fatalf("unexpected error: %v", res["error"])
	}
	if len(repo.items) != 1 {
		t.Fatalf("inserted %d routines", len(repo.items))
	}
	want := time.Date(2026, 3, 10, 10, 0, 0, 0, time.UTC)
	if repo.items[0].EndsAt == nil || !repo.items[0].EndsAt.Equal(want) {
		t.Fatalf("ends_at = %v, want %v", repo.items[0].EndsAt, want)
	}
	if res["ends_at"] != "2026-03-10T10:00:00Z" {
		t.Fatalf("result ends_at = %v", res["ends_at"])
	}
}

func TestCreateRoutineRejectsPastOrInvalidEndsAt(t *testing.T) {
	cases := []string{"2026-03-10T08:00:00Z", "mañana"}
	for _, endsAt := range cases {
		repo := &fakeRoutineRepo{}
		registry := routineTools(t, repo, &fakeValidator{}, 20)
		res := registry.Execute(context.Background(), llm.ToolCall{
			Name: ToolCreateRoutine,
			Args: map[string]any{
				"name": "one-off", "prompt": "p", "cron": "0 9 11 12 *", "ends_at": endsAt,
			},
		})
		if _, failed := res["error"]; !failed {
			t.Fatalf("ends_at %q accepted, want rejection", endsAt)
		}
		if len(repo.items) != 0 {
			t.Fatalf("ends_at %q stored a routine", endsAt)
		}
	}
}

func TestListRoutinesMarksExpired(t *testing.T) {
	now := time.Date(2026, 3, 10, 9, 0, 0, 0, time.UTC)
	past := now.Add(-time.Hour)
	future := now.Add(time.Hour)
	repo := &fakeRoutineRepo{items: []domain.Routine{
		{ID: 1, Name: "vieja", CronExpr: "0 8 10 3 *", Status: domain.RoutineActive, EndsAt: &past},
		{ID: 2, Name: "nueva", CronExpr: "0 10 10 3 *", Status: domain.RoutineActive, EndsAt: &future},
	}, nextID: 2}
	registry := routineTools(t, repo, &fakeValidator{}, 20)

	res := registry.Execute(context.Background(), llm.ToolCall{Name: ToolListRoutines, Args: map[string]any{}})
	if _, failed := res["error"]; failed {
		t.Fatalf("unexpected error: %v", res["error"])
	}
	routines := res["routines"].([]map[string]any)
	if routines[0]["expired"] != true {
		t.Fatalf("expired one-shot has expired=%v, want true", routines[0]["expired"])
	}
	if routines[1]["expired"] != false {
		t.Fatalf("live one-shot has expired=%v, want false", routines[1]["expired"])
	}
}
