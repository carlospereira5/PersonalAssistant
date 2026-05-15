package scheduler

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"

	charm "github.com/charmbracelet/log"
	"github.com/robfig/cron/v3"

	"github.com/carlospereira5/PersonalAssistant/agent"
	agentllm "github.com/carlospereira5/PersonalAssistant/agent/llm"
	"github.com/carlospereira5/PersonalAssistant/internal/domain"
)

// --- Mocks ---

type mockSchedulerRepo struct {
	routines    []domain.ScheduledRoutine
	getAllErr   error
	updateCalls []schedulerUpdateCall
}

type schedulerUpdateCall struct {
	id        int64
	lastError string
}

func (m *mockSchedulerRepo) Create(_ context.Context, _, _ string) (int64, error) {
	return 0, nil
}

func (m *mockSchedulerRepo) GetAll(_ context.Context) ([]domain.ScheduledRoutine, error) {
	return m.routines, m.getAllErr
}

func (m *mockSchedulerRepo) GetByID(_ context.Context, _ int64) (domain.ScheduledRoutine, error) {
	return domain.ScheduledRoutine{}, nil
}

func (m *mockSchedulerRepo) Delete(_ context.Context, _ int64) error {
	return nil
}

func (m *mockSchedulerRepo) UpdateStatus(_ context.Context, _ int64, _ string) error {
	return nil
}

func (m *mockSchedulerRepo) UpdateLastRun(_ context.Context, id int64, lastError string) error {
	m.updateCalls = append(m.updateCalls, schedulerUpdateCall{id: id, lastError: lastError})
	return nil
}

type mockConfigRepo struct {
	values map[string]string
	getErr error
}

func (m *mockConfigRepo) Get(_ context.Context, key string) (string, error) {
	if m.getErr != nil {
		return "", m.getErr
	}
	if m.values == nil {
		return "", fmt.Errorf("key not found: %s", key)
	}
	v, ok := m.values[key]
	if !ok {
		return "", fmt.Errorf("key not found: %s", key)
	}
	return v, nil
}

func (m *mockConfigRepo) Set(_ context.Context, _, _ string) error {
	return nil
}

type mockMessenger struct {
	sent []agent.Message
	err  error
}

func (m *mockMessenger) Send(_ context.Context, msg agent.Message) error {
	m.sent = append(m.sent, msg)
	return m.err
}

type mockSession struct {
	text string
	err  error
}

func (m *mockSession) Send(_ context.Context, _ string) (string, []agentllm.ToolCall, error) {
	return m.text, nil, m.err
}

func (m *mockSession) SendToolResults(_ context.Context, _ []agentllm.ToolResult) (string, []agentllm.ToolCall, error) {
	panic("not implemented")
}

func (m *mockSession) Stream(_ context.Context, _ string) (<-chan agentllm.StreamEvent, error) {
	panic("not implemented")
}

func (m *mockSession) StreamToolResults(_ context.Context, _ []agentllm.ToolResult) (<-chan agentllm.StreamEvent, error) {
	panic("not implemented")
}

func (m *mockSession) InjectAssistantMessage(_ string) {}

type mockLLM struct {
	session agentllm.Session
	err     error
}

func (m *mockLLM) NewSession(_ context.Context, _ string, _ []agentllm.ToolDef) (agentllm.Session, error) {
	if m.err != nil {
		return nil, m.err
	}
	return m.session, nil
}

func (m *mockLLM) Transcribe(_ context.Context, _ []byte) (string, error) {
	panic("not implemented")
}

func (m *mockLLM) AnalyzeImage(_ context.Context, _ []byte, _, _ string) (string, error) {
	panic("not implemented")
}

// --- Helpers ---

func newTestModule(
	repo domain.SchedulerRepository,
	cfg domain.ConfigRepository,
	msg agent.Messenger,
	llm agentllm.LLM,
) *Module {
	return &Module{
		repo:       repo,
		configRepo: cfg,
		messenger:  msg,
		bgLLM:      llm,
		cronParser: cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow),
		logger:     charm.NewWithOptions(io.Discard, charm.Options{Level: charm.DebugLevel}),
	}
}

// --- Tests ---

func TestExecuteDue_SendsAndUpdates(t *testing.T) {
	repo := &mockSchedulerRepo{
		routines: []domain.ScheduledRoutine{
			{
				ID:       1,
				CronExpr: "* * * * *",
				Status:   "active",
				Prompt:   "test prompt",
			},
		},
	}
	cfg := &mockConfigRepo{values: map[string]string{"admin_jid": "admin@bot"}}
	msg := &mockMessenger{}
	session := &mockSession{text: "result text"}
	llm := &mockLLM{session: session}

	m := newTestModule(repo, cfg, msg, llm)
	m.executeDue(context.Background())

	if len(msg.sent) != 1 {
		t.Fatalf("expected 1 sent message, got %d", len(msg.sent))
	}
	got := msg.sent[0].Payload().(string)
	if !strings.Contains(got, "test prompt") || !strings.Contains(got, "result text") {
		t.Errorf("message content missing prompt or result: %q", got)
	}

	if len(repo.updateCalls) != 1 {
		t.Fatalf("expected 1 UpdateLastRun call, got %d", len(repo.updateCalls))
	}
	if repo.updateCalls[0].id != 1 {
		t.Errorf("expected update for routine 1, got %d", repo.updateCalls[0].id)
	}
	if repo.updateCalls[0].lastError != "" {
		t.Errorf("expected lastError empty, got %q", repo.updateCalls[0].lastError)
	}
}

func TestExecuteDue_NoAdminJID_DoesNotPanic(t *testing.T) {
	repo := &mockSchedulerRepo{
		routines: []domain.ScheduledRoutine{
			{
				ID:       1,
				CronExpr: "* * * * *",
				Status:   "active",
				Prompt:   "test",
			},
		},
	}
	cfg := &mockConfigRepo{getErr: errors.New("no admin jid")}
	msg := &mockMessenger{}
	llm := &mockLLM{}

	m := newTestModule(repo, cfg, msg, llm)
	m.executeDue(context.Background())

	if len(msg.sent) != 0 {
		t.Errorf("expected 0 sent messages, got %d", len(msg.sent))
	}
	if len(repo.updateCalls) != 0 {
		t.Errorf("expected 0 UpdateLastRun calls, got %d", len(repo.updateCalls))
	}
}

func TestExecuteDue_NoDueRoutines_NothingSent(t *testing.T) {
	repo := &mockSchedulerRepo{
		routines: []domain.ScheduledRoutine{
			{
				ID:       2,
				CronExpr: "0 0 1 1 *", // next Jan 1 — far in the future
				Status:   "active",
				Prompt:   "test",
			},
		},
	}
	cfg := &mockConfigRepo{values: map[string]string{"admin_jid": "admin@bot"}}
	msg := &mockMessenger{}
	llm := &mockLLM{}

	m := newTestModule(repo, cfg, msg, llm)
	m.executeDue(context.Background())

	if len(msg.sent) != 0 {
		t.Errorf("expected 0 sent messages, got %d", len(msg.sent))
	}
	if len(repo.updateCalls) != 0 {
		t.Errorf("expected 0 UpdateLastRun calls, got %d", len(repo.updateCalls))
	}
}

func TestExecuteDue_PausedRoutine_Skipped(t *testing.T) {
	repo := &mockSchedulerRepo{
		routines: []domain.ScheduledRoutine{
			{
				ID:       3,
				CronExpr: "* * * * *",
				Status:   "paused",
				Prompt:   "should not run",
			},
		},
	}
	cfg := &mockConfigRepo{values: map[string]string{"admin_jid": "admin@bot"}}
	msg := &mockMessenger{}
	llm := &mockLLM{}

	m := newTestModule(repo, cfg, msg, llm)
	m.executeDue(context.Background())

	if len(msg.sent) != 0 {
		t.Errorf("expected 0 sent messages, got %d", len(msg.sent))
	}
	if len(repo.updateCalls) != 0 {
		t.Errorf("expected 0 UpdateLastRun calls, got %d", len(repo.updateCalls))
	}
}

func TestExecuteDue_LLMError_UpdatesLastError(t *testing.T) {
	repo := &mockSchedulerRepo{
		routines: []domain.ScheduledRoutine{
			{
				ID:       4,
				CronExpr: "* * * * *",
				Status:   "active",
				Prompt:   "test",
			},
		},
	}
	cfg := &mockConfigRepo{values: map[string]string{"admin_jid": "admin@bot"}}
	msg := &mockMessenger{}
	session := &mockSession{err: errors.New("llm error")}
	llm := &mockLLM{session: session}

	m := newTestModule(repo, cfg, msg, llm)
	m.executeDue(context.Background())

	if len(msg.sent) != 0 {
		t.Errorf("expected 0 sent messages on LLM error, got %d", len(msg.sent))
	}
	if len(repo.updateCalls) != 1 {
		t.Fatalf("expected 1 UpdateLastRun call, got %d", len(repo.updateCalls))
	}
	if !strings.Contains(repo.updateCalls[0].lastError, "llm error") {
		t.Errorf("expected lastError to contain 'llm error', got %q", repo.updateCalls[0].lastError)
	}
}

func TestExecuteDue_SendError_StillUpdatesLastRun(t *testing.T) {
	repo := &mockSchedulerRepo{
		routines: []domain.ScheduledRoutine{
			{
				ID:       5,
				CronExpr: "* * * * *",
				Status:   "active",
				Prompt:   "test",
			},
		},
	}
	cfg := &mockConfigRepo{values: map[string]string{"admin_jid": "admin@bot"}}
	msg := &mockMessenger{err: errors.New("send failed")}
	session := &mockSession{text: "ok"}
	llm := &mockLLM{session: session}

	m := newTestModule(repo, cfg, msg, llm)
	m.executeDue(context.Background())

	if len(msg.sent) != 1 {
		t.Errorf("expected 1 sent message attempt, got %d", len(msg.sent))
	}
	if len(repo.updateCalls) != 1 {
		t.Fatalf("expected 1 UpdateLastRun call, got %d", len(repo.updateCalls))
	}
	if repo.updateCalls[0].lastError != "" {
		t.Errorf("expected lastError empty, got %q", repo.updateCalls[0].lastError)
	}
}

func TestExecuteDue_MultipleRoutines_MixedDue(t *testing.T) {
	repo := &mockSchedulerRepo{
		routines: []domain.ScheduledRoutine{
			{
				ID:       6,
				CronExpr: "* * * * *", // due
				Status:   "active",
				Prompt:   "due routine",
			},
			{
				ID:       7,
				CronExpr: "* * * * *", // skipped — paused
				Status:   "paused",
				Prompt:   "paused routine",
			},
			{
				ID:       8,
				CronExpr: "0 0 1 1 *", // not due — far future
				Status:   "active",
				Prompt:   "future routine",
			},
		},
	}
	cfg := &mockConfigRepo{values: map[string]string{"admin_jid": "admin@bot"}}
	msg := &mockMessenger{}
	session := &mockSession{text: "result"}
	llm := &mockLLM{session: session}

	m := newTestModule(repo, cfg, msg, llm)
	m.executeDue(context.Background())

	if len(msg.sent) != 1 {
		t.Fatalf("expected 1 sent message, got %d", len(msg.sent))
	}
	if !strings.Contains(msg.sent[0].Payload().(string), "due routine") {
		t.Errorf("expected message to contain 'due routine', got %q", msg.sent[0].Payload().(string))
	}
	if len(repo.updateCalls) != 1 {
		t.Fatalf("expected 1 UpdateLastRun call, got %d", len(repo.updateCalls))
	}
	if repo.updateCalls[0].id != 6 {
		t.Errorf("expected update for routine 6, got %d", repo.updateCalls[0].id)
	}
}
