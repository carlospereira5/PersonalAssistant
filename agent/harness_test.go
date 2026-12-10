package agent

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/carlospereira5/PersonalAssistant/agent/assembly"
	"github.com/carlospereira5/PersonalAssistant/agent/llm"
	"github.com/carlospereira5/PersonalAssistant/internal/domain"
)

var fixedNow = time.Date(2026, 3, 10, 22, 0, 0, 0, time.UTC)

// recorder tracks cross-fake ordering, e.g. "assemble before persist".
type recorder struct {
	events []string
}

func (r *recorder) add(event string) {
	r.events = append(r.events, event)
}

func (r *recorder) index(event string) int {
	for i, e := range r.events {
		if e == event {
			return i
		}
	}
	return -1
}

type fakePrompts struct {
	rec    *recorder
	system string
	err    error
	mode   assembly.Mode
	at     time.Time
}

func (f *fakePrompts) Build(_ context.Context, mode assembly.Mode, now time.Time) (string, error) {
	f.rec.add("assemble")
	f.mode = mode
	f.at = now
	return f.system, f.err
}

type fakeMessages struct {
	rec      *recorder
	appended []domain.Message
	err      error
}

func (f *fakeMessages) Append(_ context.Context, m domain.Message) (int64, error) {
	f.rec.add("persist:" + string(m.Role))
	if f.err != nil {
		return 0, f.err
	}
	f.appended = append(f.appended, m)
	return int64(len(f.appended)), nil
}

func (f *fakeMessages) ListByDay(context.Context, time.Time, *time.Location) ([]domain.Message, error) {
	return f.appended, nil
}

func (f *fakeMessages) ListSince(context.Context, time.Time) ([]domain.Message, error) {
	return f.appended, nil
}

func (f *fakeMessages) LastUserMessage(context.Context) (domain.Message, bool, error) {
	for i := len(f.appended) - 1; i >= 0; i-- {
		if f.appended[i].Role == domain.RoleUser {
			return f.appended[i], true, nil
		}
	}
	return domain.Message{}, false, nil
}

type fakeCompletion struct {
	responses []llm.CompletionResponse
	requests  []llm.CompletionRequest
	err       error
}

func (f *fakeCompletion) Complete(_ context.Context, req llm.CompletionRequest) (llm.CompletionResponse, error) {
	f.requests = append(f.requests, req)
	if f.err != nil {
		return llm.CompletionResponse{}, f.err
	}
	i := len(f.requests) - 1
	if i >= len(f.responses) {
		return llm.CompletionResponse{}, errors.New("fake completion: unexpected call")
	}
	return f.responses[i], nil
}

type fakeOutbound struct {
	sent []string
	err  error
}

func (f *fakeOutbound) send(_ context.Context, text string) error {
	if f.err != nil {
		return f.err
	}
	f.sent = append(f.sent, text)
	return nil
}

type harnessFixture struct {
	harness    *Harness
	rec        *recorder
	prompts    *fakePrompts
	messages   *fakeMessages
	completion *fakeCompletion
	outbound   *fakeOutbound
}

func newHarness(t *testing.T, responses ...llm.CompletionResponse) *harnessFixture {
	t.Helper()

	rec := &recorder{}
	fixture := &harnessFixture{
		rec:        rec,
		prompts:    &fakePrompts{rec: rec, system: "SISTEMA"},
		messages:   &fakeMessages{rec: rec},
		completion: &fakeCompletion{responses: responses},
		outbound:   &fakeOutbound{},
	}

	harness, err := New(Config{
		Prompts:    fixture.prompts,
		Completion: fixture.completion,
		Messages:   fixture.messages,
		Outbound:   fixture.outbound.send,
		Now:        func() time.Time { return fixedNow },
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	fixture.harness = harness
	return fixture
}

func TestChatDeliversAndRecordsBothTurns(t *testing.T) {
	fixture := newHarness(t, llm.CompletionResponse{Text: "  Hola, ¿en qué te ayudo?  "})

	reply, err := fixture.harness.Chat(context.Background(), "hola")
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}

	if reply != "Hola, ¿en qué te ayudo?" {
		t.Fatalf("reply = %q", reply)
	}
	if len(fixture.outbound.sent) != 1 || fixture.outbound.sent[0] != reply {
		t.Fatalf("outbound = %v", fixture.outbound.sent)
	}

	if len(fixture.messages.appended) != 2 {
		t.Fatalf("recorded %d messages, want 2", len(fixture.messages.appended))
	}
	userTurn, agentTurn := fixture.messages.appended[0], fixture.messages.appended[1]
	if userTurn.Role != domain.RoleUser || userTurn.Content != "hola" || userTurn.Mode != domain.ModeReactive {
		t.Fatalf("user turn = %+v", userTurn)
	}
	if agentTurn.Role != domain.RoleAgent || agentTurn.Content != reply || agentTurn.Mode != domain.ModeReactive {
		t.Fatalf("agent turn = %+v", agentTurn)
	}

	request := fixture.completion.requests[0]
	if request.MaxTokens != maxTokensReactive {
		t.Fatalf("max tokens = %d, want %d", request.MaxTokens, maxTokensReactive)
	}
	if request.System != "SISTEMA" {
		t.Fatalf("system prompt = %q", request.System)
	}
	if len(request.Messages) != 1 || request.Messages[0].Role != llm.RoleUser {
		t.Fatalf("history = %+v", request.Messages)
	}
	if fixture.prompts.mode != assembly.ModeReactive || !fixture.prompts.at.Equal(fixedNow) {
		t.Fatalf("assembled mode=%s at=%s", fixture.prompts.mode, fixture.prompts.at)
	}
}

func TestChatAssemblesBeforeRecordingUser(t *testing.T) {
	fixture := newHarness(t, llm.CompletionResponse{Text: "ok"})

	if _, err := fixture.harness.Chat(context.Background(), "hola"); err != nil {
		t.Fatalf("Chat: %v", err)
	}

	assembled := fixture.rec.index("assemble")
	persisted := fixture.rec.index("persist:user")
	if assembled == -1 || persisted == -1 {
		t.Fatalf("missing events: %v", fixture.rec.events)
	}
	if assembled > persisted {
		t.Fatalf("prompt must be assembled before the user turn is stored: %v", fixture.rec.events)
	}
}

func TestChatKeepsUserMessageWhenInferenceFails(t *testing.T) {
	fixture := newHarness(t)
	fixture.completion.err = errors.New("provider down")

	if _, err := fixture.harness.Chat(context.Background(), "hola"); err == nil {
		t.Fatal("expected error")
	}

	if len(fixture.messages.appended) != 1 || fixture.messages.appended[0].Role != domain.RoleUser {
		t.Fatalf("user message must survive a failed inference: %+v", fixture.messages.appended)
	}
	if len(fixture.outbound.sent) != 0 {
		t.Fatalf("nothing must be sent: %v", fixture.outbound.sent)
	}
}

func TestChatDoesNotRecordReplyWhenDeliveryFails(t *testing.T) {
	fixture := newHarness(t, llm.CompletionResponse{Text: "ok"})
	fixture.outbound.err = errors.New("channel down")

	if _, err := fixture.harness.Chat(context.Background(), "hola"); err == nil {
		t.Fatal("expected error")
	}

	if len(fixture.messages.appended) != 1 {
		t.Fatalf("only the user turn may be recorded, got %+v", fixture.messages.appended)
	}
}

func TestChatRunsToolLoopAndFeedsResultBack(t *testing.T) {
	repo := newFakeTaskRepo()
	tools := taskTools(t, repo)

	rec := &recorder{}
	fixture := &harnessFixture{
		rec:      rec,
		prompts:  &fakePrompts{rec: rec, system: "SISTEMA"},
		messages: &fakeMessages{rec: rec},
		completion: &fakeCompletion{responses: []llm.CompletionResponse{
			{ToolCalls: []llm.ToolCall{{
				ID: "call-1", Name: ToolCreateTask,
				Args: map[string]any{"name": "comprar pan", "deadline": "2026-03-11"},
			}}},
			{Text: "Listo, la agregué."},
		}},
		outbound: &fakeOutbound{},
	}
	harness, err := New(Config{
		Prompts:    fixture.prompts,
		Completion: fixture.completion,
		Tools:      tools,
		Messages:   fixture.messages,
		Outbound:   fixture.outbound.send,
		Now:        func() time.Time { return fixedNow },
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	reply, err := harness.Chat(context.Background(), "agregá comprar pan para mañana")
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	if reply != "Listo, la agregué." {
		t.Fatalf("reply = %q", reply)
	}

	if len(repo.tasks) != 1 || repo.tasks[0].Name != "comprar pan" {
		t.Fatalf("task not created: %+v", repo.tasks)
	}
	if repo.tasks[0].Deadline == nil || !repo.tasks[0].Deadline.Equal(time.Date(2026, 3, 11, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("deadline = %v", repo.tasks[0].Deadline)
	}

	if len(fixture.completion.requests) != 2 {
		t.Fatalf("expected two inferences, got %d", len(fixture.completion.requests))
	}
	second := fixture.completion.requests[1].Messages
	if len(second) != 3 {
		t.Fatalf("second history = %+v", second)
	}
	if second[1].Role != llm.RoleAssistant || len(second[1].ToolCalls) != 1 || second[1].ToolCalls[0].ID != "call-1" {
		t.Fatalf("assistant tool call not echoed: %+v", second[1])
	}
	if second[2].Role != llm.RoleTool || second[2].ToolCallID != "call-1" {
		t.Fatalf("tool result not paired by id: %+v", second[2])
	}
	if !strings.Contains(second[2].Content, "comprar pan") {
		t.Fatalf("tool result = %q", second[2].Content)
	}
}

func TestChatFeedsToolErrorsBackToTheModel(t *testing.T) {
	fixture := newHarness(t,
		llm.CompletionResponse{ToolCalls: []llm.ToolCall{{ID: "call-1", Name: "does_not_exist"}}},
		llm.CompletionResponse{Text: "no pude"},
	)

	if _, err := fixture.harness.Chat(context.Background(), "hola"); err != nil {
		t.Fatalf("Chat: %v", err)
	}

	toolMessage := fixture.completion.requests[1].Messages[2]
	if !strings.Contains(toolMessage.Content, "unknown tool") {
		t.Fatalf("tool message = %q", toolMessage.Content)
	}
}

func TestChatStopsAtMaxIterations(t *testing.T) {
	rec := &recorder{}
	completion := &fakeCompletion{responses: []llm.CompletionResponse{
		{ToolCalls: []llm.ToolCall{{ID: "a", Name: "does_not_exist"}}},
		{ToolCalls: []llm.ToolCall{{ID: "b", Name: "does_not_exist"}}},
		{ToolCalls: []llm.ToolCall{{ID: "c", Name: "does_not_exist"}}},
	}}

	harness, err := New(Config{
		Prompts:       &fakePrompts{rec: rec},
		Completion:    completion,
		Messages:      &fakeMessages{rec: rec},
		Outbound:      (&fakeOutbound{}).send,
		MaxIterations: 2,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	if _, err := harness.Chat(context.Background(), "hola"); err == nil || !strings.Contains(err.Error(), "tool rounds") {
		t.Fatalf("err = %v", err)
	}
	if len(completion.requests) != 2 {
		t.Fatalf("ran %d inferences, want 2", len(completion.requests))
	}
}

func TestChatRejectsEmptyMessage(t *testing.T) {
	fixture := newHarness(t, llm.CompletionResponse{Text: "ok"})

	if _, err := fixture.harness.Chat(context.Background(), "   "); err == nil {
		t.Fatal("expected error")
	}
	if len(fixture.messages.appended) != 0 || len(fixture.completion.requests) != 0 {
		t.Fatal("nothing may happen for an empty message")
	}
}

func TestChatReplacesEmptyReply(t *testing.T) {
	fixture := newHarness(t, llm.CompletionResponse{Text: "   "})

	reply, err := fixture.harness.Chat(context.Background(), "hola")
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	if reply != emptyResponse {
		t.Fatalf("reply = %q", reply)
	}
	if len(fixture.outbound.sent) != 1 || fixture.outbound.sent[0] != emptyResponse {
		t.Fatalf("outbound = %v", fixture.outbound.sent)
	}
}

func TestNewRequiresDependencies(t *testing.T) {
	fixture := newHarness(t)

	cases := map[string]Config{
		"prompts":    {Completion: fixture.completion, Messages: fixture.messages, Outbound: fixture.outbound.send},
		"completion": {Prompts: fixture.prompts, Messages: fixture.messages, Outbound: fixture.outbound.send},
		"messages":   {Prompts: fixture.prompts, Completion: fixture.completion, Outbound: fixture.outbound.send},
		"outbound":   {Prompts: fixture.prompts, Completion: fixture.completion, Messages: fixture.messages},
	}
	for name, cfg := range cases {
		if _, err := New(cfg); err == nil {
			t.Fatalf("%s: expected validation error", name)
		}
	}
}
