package agent

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/carlospereira5/PersonalAssistant/agent/assembly"
	"github.com/carlospereira5/PersonalAssistant/agent/llm"
	"github.com/carlospereira5/PersonalAssistant/internal/db"
	"github.com/carlospereira5/PersonalAssistant/internal/domain"
)

// TestReactivePathEndToEnd wires the real store, the real assembler and the
// real task tools. It proves three things the unit fakes cannot: the user
// message is what the next prompt sees, the reply is persisted, and a
// reactive turn never touches the proactive quota.
func TestReactivePathEndToEnd(t *testing.T) {
	ctx := context.Background()

	store, err := db.Open(ctx, filepath.Join(t.TempDir(), "assistant.db"), nil)
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { store.Close() })
	if err := store.Migrate(ctx); err != nil {
		t.Fatalf("Migrate: %v", err)
	}

	messages := db.NewMessageRepo(store)
	initiatives := db.NewInitiativeRepo(store)

	loc := time.FixedZone("ART", -3*60*60)
	clock := func() time.Time { return fixedNow.In(loc) }

	assembler, err := assembly.New(assembly.Sources{
		Soul:        "Soy Aria.",
		Profile:     func(context.Context) (string, error) { return "El usuario vive en Buenos Aires.", nil },
		Messages:    messages,
		Tasks:       db.NewTaskRepo(store),
		Initiatives: initiatives,
		Diary:       db.NewDiaryRepo(store),
		Location:    loc,
	})
	if err != nil {
		t.Fatalf("assembly.New: %v", err)
	}

	registry, err := NewTools(NewTaskTools(db.NewTaskRepo(store), loc, clock)...)
	if err != nil {
		t.Fatalf("NewTools: %v", err)
	}

	var sent []string
	completion := &fakeCompletion{responses: []llm.CompletionResponse{
		{ToolCalls: []llm.ToolCall{{
			ID: "call-1", Name: ToolCreateTask,
			Args: map[string]any{"name": "comprar pan", "deadline": "2026-03-11"},
		}}},
		{Text: "Anotado para mañana."},
	}}

	harness, err := New(Config{
		Prompts:    assembler,
		Completion: completion,
		Tools:      registry,
		Messages:   messages,
		Outbound: func(_ context.Context, text string) error {
			sent = append(sent, text)
			return nil
		},
		Now: clock,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	if _, err := harness.Chat(ctx, "anotá comprar pan para mañana"); err != nil {
		t.Fatalf("Chat: %v", err)
	}

	if len(sent) != 1 || sent[0] != "Anotado para mañana." {
		t.Fatalf("sent = %v", sent)
	}

	// The prompt the model saw contains the identity and the profile, and the
	// first inference happens before any reply exists.
	first := completion.requests[0]
	if !strings.Contains(first.System, "Soy Aria.") || !strings.Contains(first.System, "Buenos Aires") {
		t.Fatalf("prompt missing context:\n%s", first.System)
	}
	if strings.Contains(first.System, "Anotado para mañana.") {
		t.Fatal("prompt must not contain the reply it is about to produce")
	}

	// Second inference happens after the user turn was stored, but the
	// assembler ran once per activation: the tool result carries the task,
	// not the conversation section.
	second := completion.requests[1]
	if len(second.Messages) != 3 {
		t.Fatalf("second history = %+v", second.Messages)
	}
	if !strings.Contains(second.Messages[2].Content, "comprar pan") {
		t.Fatalf("tool result = %q", second.Messages[2].Content)
	}

	// Both turns are in the log, in order, marked reactive.
	today, err := messages.ListByDay(ctx, fixedNow.In(loc), loc)
	if err != nil {
		t.Fatalf("ListByDay: %v", err)
	}
	if len(today) != 2 {
		t.Fatalf("stored %d messages, want 2: %+v", len(today), today)
	}
	if today[0].Role != domain.RoleUser || today[1].Role != domain.RoleAgent {
		t.Fatalf("turns out of order: %+v", today)
	}

	// Reactive speech never consumes the proactive quota.
	used, err := initiatives.CountByDay(ctx, fixedNow.In(loc), loc)
	if err != nil {
		t.Fatalf("CountByDay: %v", err)
	}
	if used != 0 {
		t.Fatalf("reactive turn consumed %d proactive slots", used)
	}
}

// TestNextActivationSeesToday asserts the assembler and the store agree on
// the day boundary: a message stored at 22:00 belongs to that local day.
func TestNextActivationSeesToday(t *testing.T) {
	ctx := context.Background()

	store, err := db.Open(ctx, filepath.Join(t.TempDir(), "assistant.db"), nil)
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { store.Close() })
	if err := store.Migrate(ctx); err != nil {
		t.Fatalf("Migrate: %v", err)
	}

	loc := time.FixedZone("ART", -3*60*60)
	at := time.Date(2026, 3, 10, 22, 0, 0, 0, loc)
	messages := db.NewMessageRepo(store)
	if _, err := messages.Append(ctx, domain.Message{
		At: at, Role: domain.RoleUser, Content: "MENSAJE DE ANOCHE", Mode: domain.ModeReactive,
	}); err != nil {
		t.Fatalf("Append: %v", err)
	}

	assembler, err := assembly.New(assembly.Sources{
		Soul:        "Soy Aria.",
		Profile:     func(context.Context) (string, error) { return "", nil },
		Messages:    messages,
		Tasks:       db.NewTaskRepo(store),
		Initiatives: db.NewInitiativeRepo(store),
		Diary:       db.NewDiaryRepo(store),
		Location:    loc,
	})
	if err != nil {
		t.Fatalf("assembly.New: %v", err)
	}

	// 22:30 the same day: the message is in the conversation section.
	prompt, err := assembler.Build(ctx, assembly.ModeReactive, at.Add(30*time.Minute))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if !strings.Contains(prompt, "MENSAJE DE ANOCHE") {
		t.Fatal("same-day message missing from the prompt")
	}

	// 01:00 the next day: it is no longer today.
	prompt, err = assembler.Build(ctx, assembly.ModeReactive, at.Add(3*time.Hour))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if strings.Contains(prompt, "MENSAJE DE ANOCHE") {
		t.Fatal("yesterday's message leaked into today")
	}
}
