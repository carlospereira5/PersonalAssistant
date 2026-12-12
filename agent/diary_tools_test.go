package agent

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/carlospereira5/PersonalAssistant/internal/domain"
)

type fakeDiary struct {
	entry domain.DiaryEntry
	found bool
}

func (f *fakeDiary) Upsert(context.Context, domain.DiaryEntry) error { return nil }

func (f *fakeDiary) Get(context.Context, time.Time, *time.Location) (domain.DiaryEntry, error) {
	if !f.found {
		return domain.DiaryEntry{}, domain.ErrNotFound
	}
	return f.entry, nil
}

func (f *fakeDiary) ListRange(context.Context, time.Time, time.Time, *time.Location) ([]domain.DiaryEntry, error) {
	return nil, nil
}

func diaryTools(t *testing.T, diary domain.DiaryRepository, messages domain.MessageRepository) *Tools {
	t.Helper()
	registry, err := NewTools(NewDiaryTools(diary, messages, time.UTC)...)
	if err != nil {
		t.Fatalf("NewTools: %v", err)
	}
	return registry
}

func TestRecallDayUsesTheDiaryWhenPresent(t *testing.T) {
	diary := &fakeDiary{
		entry: domain.DiaryEntry{
			Day:        time.Date(2026, 3, 9, 0, 0, 0, 0, time.UTC),
			Summary:    "Fui al médico.",
			Highlights: []string{"Turno médico"},
			Timeline:   []domain.TimelinePoint{{At: "13:41", Text: "Fue al médico"}},
		},
		found: true,
	}
	tools := diaryTools(t, diary, &fakeMessages{rec: &recorder{}})

	result := callTool(t, tools, ToolRecallDay, map[string]any{"day": "2026-03-09"})
	if result["error"] != nil {
		t.Fatalf("result = %v", result)
	}
	if result["source"] != "diary" || result["summary"] != "Fui al médico." {
		t.Fatalf("result = %v", result)
	}
	if result["warning"] != nil {
		t.Fatalf("a consolidated day must not warn: %v", result)
	}

	timeline, ok := result["timeline"].([]map[string]string)
	if !ok || len(timeline) != 1 {
		t.Fatalf("timeline = %v", result["timeline"])
	}
	if timeline[0]["at"] != "13:41" || timeline[0]["text"] != "Fue al médico" {
		t.Fatalf("timeline point = %v", timeline[0])
	}
}

func TestRecallDayFallsBackToRawMessages(t *testing.T) {
	at := time.Date(2026, 3, 9, 18, 30, 0, 0, time.UTC)
	messages := &fakeMessages{rec: &recorder{}, appended: []domain.Message{
		{ID: 1, At: at, Role: domain.RoleUser, Content: "hola"},
		{ID: 2, At: at.Add(time.Minute), Role: domain.RoleAgent, Content: "¿qué hiciste?"},
	}}

	result := callTool(t, diaryTools(t, &fakeDiary{}, messages), ToolRecallDay, map[string]any{"day": "2026-03-09"})
	if result["error"] != nil {
		t.Fatalf("result = %v", result)
	}
	if result["source"] != "messages" {
		t.Fatalf("source = %v", result["source"])
	}
	if result["warning"] == nil {
		t.Fatal("the fallback must warn that there is no diary")
	}
	if result["count"] != 2 {
		t.Fatalf("count = %v", result["count"])
	}

	turns, ok := result["messages"].([]map[string]any)
	if !ok || len(turns) != 2 {
		t.Fatalf("turns = %v", result["messages"])
	}
	if turns[0]["at"] != "18:30" || turns[0]["role"] != "user" {
		t.Fatalf("first turn = %v", turns[0])
	}
}

func TestRecallDayRejectsBadDate(t *testing.T) {
	tools := diaryTools(t, &fakeDiary{}, &fakeMessages{rec: &recorder{}})

	result := callTool(t, tools, ToolRecallDay, map[string]any{"day": "ayer"})
	if result["error"] == nil || !strings.Contains(result["error"].(string), "YYYY-MM-DD") {
		t.Fatalf("result = %v", result)
	}
}

func TestRecallDayCapsRawMessages(t *testing.T) {
	at := time.Date(2026, 3, 9, 8, 0, 0, 0, time.UTC)
	turns := make([]domain.Message, 0, maxRecallMessages+5)
	for i := 0; i < maxRecallMessages+5; i++ {
		turns = append(turns, domain.Message{ID: int64(i + 1), At: at.Add(time.Duration(i) * time.Minute), Role: domain.RoleUser, Content: "x"})
	}

	result := callTool(t, diaryTools(t, &fakeDiary{}, &fakeMessages{rec: &recorder{}, appended: turns}), ToolRecallDay, map[string]any{"day": "2026-03-09"})
	if result["count"] != len(turns) {
		t.Fatalf("count = %v", result["count"])
	}
	if got := len(result["messages"].([]map[string]any)); got != maxRecallMessages {
		t.Fatalf("rendered %d messages, want %d", got, maxRecallMessages)
	}
}

// Ensure the tool definition keeps its required parameter.
func TestRecallDayDefinition(t *testing.T) {
	tools := diaryTools(t, &fakeDiary{}, &fakeMessages{rec: &recorder{}})
	defs := tools.Defs()
	if len(defs) != 1 || defs[0].Name != ToolRecallDay || len(defs[0].Required) != 1 {
		t.Fatalf("defs = %+v", defs)
	}
	if defs[0].Parameters[0].Type != "string" {
		t.Fatalf("parameter type = %q", defs[0].Parameters[0].Type)
	}
}
