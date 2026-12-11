package agent

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/carlospereira5/PersonalAssistant/agent/llm"
	"github.com/carlospereira5/PersonalAssistant/internal/domain"
)

// fakeTaskRepo keeps tasks in memory. It is deliberately literal: it stores
// what it is given, so tests prove the tool layer, not the SQL.
type fakeTaskRepo struct {
	tasks  []domain.Task
	nextID int64
	err    error
}

func newFakeTaskRepo(tasks ...domain.Task) *fakeTaskRepo {
	return &fakeTaskRepo{tasks: tasks}
}

func (f *fakeTaskRepo) Create(_ context.Context, name string, deadline *time.Time, description string) (int64, error) {
	if f.err != nil {
		return 0, f.err
	}
	f.nextID++
	f.tasks = append(f.tasks, domain.Task{
		ID: f.nextID, Name: name, Deadline: deadline,
		Status: domain.TaskPending, Description: description,
	})
	return f.nextID, nil
}

func (f *fakeTaskRepo) GetByID(_ context.Context, id int64) (domain.Task, error) {
	for _, task := range f.tasks {
		if task.ID == id {
			return task, nil
		}
	}
	return domain.Task{}, domain.ErrNotFound
}

func (f *fakeTaskRepo) ListAll(context.Context) ([]domain.Task, error) {
	return f.tasks, f.err
}

func (f *fakeTaskRepo) ListRange(_ context.Context, from, to time.Time) ([]domain.Task, error) {
	var out []domain.Task
	for _, task := range f.tasks {
		if task.Deadline == nil {
			continue
		}
		if !task.Deadline.Before(from) && task.Deadline.Before(to) {
			out = append(out, task)
		}
	}
	return out, nil
}

func (f *fakeTaskRepo) ListOverdue(_ context.Context, now time.Time) ([]domain.Task, error) {
	var out []domain.Task
	for _, task := range f.tasks {
		if task.Deadline != nil && task.Deadline.Before(now) && isOpen(task) {
			out = append(out, task)
		}
	}
	return out, nil
}

func (f *fakeTaskRepo) UpdateStatus(_ context.Context, id int64, status domain.TaskStatus) error {
	if f.err != nil {
		return f.err
	}
	for i := range f.tasks {
		if f.tasks[i].ID == id {
			f.tasks[i].Status = status
			return nil
		}
	}
	return domain.ErrNotFound
}

func (f *fakeTaskRepo) Delete(_ context.Context, id int64) error {
	for i := range f.tasks {
		if f.tasks[i].ID == id {
			f.tasks = append(f.tasks[:i], f.tasks[i+1:]...)
			return nil
		}
	}
	return domain.ErrNotFound
}

func taskTools(t *testing.T, repo domain.TaskRepository) *Tools {
	t.Helper()
	registry, err := NewTools(NewTaskTools(repo, time.UTC, func() time.Time { return fixedNow })...)
	if err != nil {
		t.Fatalf("NewTools: %v", err)
	}
	return registry
}

func callTool(t *testing.T, tools *Tools, name string, args map[string]any) map[string]any {
	t.Helper()
	return tools.Execute(context.Background(), llmToolCall(name, args))
}

func TestCreateTaskParsesDateOnlyAsLocalMidnight(t *testing.T) {
	zone := time.FixedZone("ART", -3*60*60)
	repo := newFakeTaskRepo()
	tools, err := NewTools(NewTaskTools(repo, zone, func() time.Time { return fixedNow })...)
	if err != nil {
		t.Fatalf("NewTools: %v", err)
	}

	result := callTool(t, tools, ToolCreateTask, map[string]any{
		"name": "comprar pan", "deadline": "2026-03-11",
	})
	if result["error"] != nil {
		t.Fatalf("result = %v", result)
	}

	want := time.Date(2026, 3, 11, 0, 0, 0, 0, zone)
	if repo.tasks[0].Deadline == nil || !repo.tasks[0].Deadline.Equal(want) {
		t.Fatalf("deadline = %v, want %v", repo.tasks[0].Deadline, want)
	}
}

func TestCreateTaskWithoutDeadlineStaysUndated(t *testing.T) {
	repo := newFakeTaskRepo()
	tools := taskTools(t, repo)

	result := callTool(t, tools, ToolCreateTask, map[string]any{"name": "llamar al dentista"})
	if result["error"] != nil {
		t.Fatalf("result = %v", result)
	}
	if repo.tasks[0].Deadline != nil {
		t.Fatalf("deadline = %v, want nil", repo.tasks[0].Deadline)
	}
}

func TestTomorrowAtNightIsNotToday(t *testing.T) {
	zone := time.FixedZone("ART", -3*60*60)
	// 22:00 local: "mañana" must land on the next day, not in today's range.
	now := time.Date(2026, 3, 10, 22, 0, 0, 0, zone)
	repo := newFakeTaskRepo()
	tools, err := NewTools(NewTaskTools(repo, zone, func() time.Time { return now })...)
	if err != nil {
		t.Fatalf("NewTools: %v", err)
	}

	callTool(t, tools, ToolCreateTask, map[string]any{"name": "comprar pan", "deadline": "2026-03-11"})

	today := callTool(t, tools, ToolListTasks, map[string]any{"range": "today"})
	if today["count"] != 0 {
		t.Fatalf("today count = %v, want 0", today["count"])
	}

	week := callTool(t, tools, ToolListTasks, map[string]any{"range": "week"})
	if week["count"] != 1 {
		t.Fatalf("week count = %v, want 1", week["count"])
	}
}

func TestListTasksRanges(t *testing.T) {
	overdue := fixedNow.Add(-48 * time.Hour)
	soon := fixedNow.Add(time.Hour)
	repo := newFakeTaskRepo(
		domain.Task{ID: 1, Name: "vencida", Deadline: &overdue, Status: domain.TaskPending},
		domain.Task{ID: 2, Name: "hoy", Deadline: &soon, Status: domain.TaskPending},
		domain.Task{ID: 3, Name: "sin fecha", Status: domain.TaskPending},
		domain.Task{ID: 4, Name: "hecha", Deadline: &soon, Status: domain.TaskDone},
	)
	tools := taskTools(t, repo)

	cases := []struct {
		span  string
		names []string
	}{
		{"today", []string{"hoy"}},
		{"week", []string{"hoy"}},
		{"overdue", []string{"vencida"}},
		{"undated", []string{"sin fecha"}},
		{"all", []string{"vencida", "hoy", "sin fecha"}},
	}

	for _, tc := range cases {
		result := callTool(t, tools, ToolListTasks, map[string]any{"range": tc.span})
		if result["error"] != nil {
			t.Fatalf("%s: %v", tc.span, result["error"])
		}
		names := taskNames(result["tasks"])
		if strings.Join(names, ",") != strings.Join(tc.names, ",") {
			t.Fatalf("%s: got %v, want %v", tc.span, names, tc.names)
		}
	}
}

func TestListTasksRejectsUnknownRange(t *testing.T) {
	tools := taskTools(t, newFakeTaskRepo())

	result := callTool(t, tools, ToolListTasks, map[string]any{"range": "quarter"})
	if result["error"] == nil {
		t.Fatalf("result = %v, want error", result)
	}
}

func TestUpdateTaskStatusNormalizesCase(t *testing.T) {
	repo := newFakeTaskRepo(domain.Task{ID: 7, Name: "x", Status: domain.TaskPending})
	tools := taskTools(t, repo)

	result := callTool(t, tools, ToolUpdateTaskStatus, map[string]any{"id": float64(7), "status": "done"})
	if result["error"] != nil {
		t.Fatalf("result = %v", result)
	}
	if repo.tasks[0].Status != domain.TaskDone {
		t.Fatalf("status = %s", repo.tasks[0].Status)
	}
}

func TestUpdateTaskStatusRejectsInvalidStatus(t *testing.T) {
	tools := taskTools(t, newFakeTaskRepo(domain.Task{ID: 7, Name: "x"}))

	result := callTool(t, tools, ToolUpdateTaskStatus, map[string]any{"id": float64(7), "status": "finished"})
	if result["error"] == nil {
		t.Fatalf("result = %v, want error", result)
	}
}

func TestCreateTaskRequiresName(t *testing.T) {
	tools := taskTools(t, newFakeTaskRepo())

	result := callTool(t, tools, ToolCreateTask, map[string]any{"deadline": "2026-03-11"})
	if result["error"] == nil {
		t.Fatalf("result = %v, want error", result)
	}
}

func TestCreateTaskRejectsInvalidDeadline(t *testing.T) {
	tools := taskTools(t, newFakeTaskRepo())

	result := callTool(t, tools, ToolCreateTask, map[string]any{"name": "x", "deadline": "mañana"})
	if result["error"] == nil {
		t.Fatalf("result = %v, want error", result)
	}
}

func TestToolPanicBecomesErrorResult(t *testing.T) {
	registry, err := NewTools(Tool{
		Definition: llmToolDef("boom"),
		Run: func(context.Context, map[string]any) (map[string]any, error) {
			panic("kaput")
		},
	})
	if err != nil {
		t.Fatalf("NewTools: %v", err)
	}

	result := callTool(t, registry, "boom", nil)
	if result["error"] == nil || !strings.Contains(result["error"].(string), "panicked") {
		t.Fatalf("result = %v", result)
	}
}

func TestToolsRejectDuplicatesAndEmptyNames(t *testing.T) {
	if _, err := NewTools(Tool{Definition: llmToolDef("a")}, Tool{Definition: llmToolDef("a")}); err == nil {
		t.Fatal("expected duplicate error")
	}
	if _, err := NewTools(Tool{}); err == nil {
		t.Fatal("expected empty name error")
	}
}

func TestToolRepositoryErrorsSurface(t *testing.T) {
	repo := newFakeTaskRepo()
	repo.err = errors.New("disk full")
	tools := taskTools(t, repo)

	result := callTool(t, tools, ToolCreateTask, map[string]any{"name": "x"})
	if result["error"] == nil || !strings.Contains(result["error"].(string), "disk full") {
		t.Fatalf("result = %v", result)
	}
}

func TestFormatDeadlineUsesLocalZone(t *testing.T) {
	// Repositories hand back UTC timestamps; the tool must render the user's
	// wall clock, not UTC, or every deadline is off by the zone offset.
	utc := time.Date(2026, 12, 11, 16, 0, 0, 0, time.UTC)
	loc := time.FixedZone("ART", -3*60*60)

	if got := formatDeadline(&utc, loc); got != "2026-12-11 13:00" {
		t.Fatalf("formatDeadline = %v, want 2026-12-11 13:00", got)
	}
	if got := formatDeadline(nil, loc); got != nil {
		t.Fatalf("nil deadline = %v, want nil", got)
	}
}

func taskNames(raw any) []string {
	tasks, _ := raw.([]map[string]any)
	names := make([]string, 0, len(tasks))
	for _, task := range tasks {
		names = append(names, task["name"].(string))
	}
	return names
}

func llmToolCall(name string, args map[string]any) llm.ToolCall {
	return llm.ToolCall{ID: "call-" + name, Name: name, Args: args}
}

func llmToolDef(name string) llm.ToolDef {
	return llm.ToolDef{Name: name, Parameters: []llm.ParamDef{{Name: "x", Type: "string"}}}
}
