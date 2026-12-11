package proactive

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/carlospereira5/PersonalAssistant/agent/assembly"
	"github.com/carlospereira5/PersonalAssistant/agent/llm"
	"github.com/carlospereira5/PersonalAssistant/internal/db"
	"github.com/carlospereira5/PersonalAssistant/internal/domain"
)

var zone = time.FixedZone("ART", -3*60*60)

type fakePrompts struct{ system string }

func (f *fakePrompts) Build(context.Context, assembly.Mode, time.Time) (string, error) {
	return f.system, nil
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

type fixture struct {
	service     *Service
	completion  *fakeCompletion
	messages    *db.MessageRepo
	initiatives *db.InitiativeRepo
	ticks       *db.TickRepo
	sent        []string
}

func newFixture(t *testing.T, responses ...llm.CompletionResponse) *fixture {
	t.Helper()
	ctx := context.Background()

	store, err := db.Open(ctx, filepath.Join(t.TempDir(), "test.db"), nil)
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { store.Close() })
	if err := store.Migrate(ctx); err != nil {
		t.Fatalf("Migrate: %v", err)
	}

	f := &fixture{
		completion:  &fakeCompletion{responses: responses},
		messages:    db.NewMessageRepo(store),
		initiatives: db.NewInitiativeRepo(store),
		ticks:       db.NewTickRepo(store),
	}

	service, err := New(Config{
		Prompts:     &fakePrompts{system: "SISTEMA"},
		Completion:  f.completion,
		Messages:    f.messages,
		Initiatives: f.initiatives,
		Ticks:       f.ticks,
		Outbound: func(_ context.Context, text string) error {
			f.sent = append(f.sent, text)
			return nil
		},
		Location: zone,
		Now:      func() time.Time { return at(9, 30) },
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	f.service = service
	return f
}

// at builds a local instant on 2026-03-10.
func at(hour, minute int) time.Time {
	return time.Date(2026, 3, 10, hour, minute, 0, 0, zone)
}

func day(offset int) time.Time {
	return at(12, 0).AddDate(0, 0, offset)
}

func TestWindowBoundaries(t *testing.T) {
	cases := []struct {
		hour int
		want bool // inside the window
	}{
		{7, false}, {8, true}, {12, true}, {22, true}, {23, false}, {0, false}, {4, false},
	}

	for _, tc := range cases {
		f := newFixture(t, llm.CompletionResponse{Text: "SKIP"})
		result, err := f.service.Run(context.Background(), at(tc.hour, 0))
		if err != nil {
			t.Fatalf("%02d:00: %v", tc.hour, err)
		}
		inside := result.Reason != ReasonOutsideWindow
		if inside != tc.want {
			t.Fatalf("%02d:00: reason = %s, want inside=%v", tc.hour, result.Reason, tc.want)
		}
		if !tc.want && len(f.completion.requests) != 0 {
			t.Fatalf("%02d:00: model was called outside the window", tc.hour)
		}
	}
}

func TestRunSendsAndRecords(t *testing.T) {
	f := newFixture(t, llm.CompletionResponse{
		Text: `{"topic":"trote","message":"¿Fuiste a trotar?"}`,
	})

	result, err := f.service.Run(context.Background(), at(15, 0))
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if result.Reason != ReasonSent || result.Topic != "trote" {
		t.Fatalf("result = %+v", result)
	}
	if len(f.sent) != 1 || f.sent[0] != "¿Fuiste a trotar?" {
		t.Fatalf("sent = %v", f.sent)
	}

	// An unbounded request makes the provider reserve the worst-case cost.
	if got := f.completion.requests[0].MaxTokens; got != maxTokensProactive {
		t.Fatalf("max tokens = %d, want %d", got, maxTokensProactive)
	}

	// Both write paths were used: the message log and the initiative record.
	msgs, err := f.messages.ListByDay(context.Background(), at(15, 0), zone)
	if err != nil {
		t.Fatalf("ListByDay: %v", err)
	}
	if len(msgs) != 1 || msgs[0].Role != domain.RoleAgent || msgs[0].Mode != domain.ModeProactive {
		t.Fatalf("messages = %+v", msgs)
	}

	used, err := f.initiatives.CountByDay(context.Background(), at(15, 0), zone)
	if err != nil {
		t.Fatalf("CountByDay: %v", err)
	}
	if used != 1 {
		t.Fatalf("quota used = %d", used)
	}

	// The window is closed: a second call in the same hour is a no-op.
	again, err := f.service.Run(context.Background(), at(15, 40))
	if err != nil {
		t.Fatalf("Run again: %v", err)
	}
	if again.Reason != ReasonAlreadyRan {
		t.Fatalf("second run = %+v", again)
	}
	if len(f.sent) != 1 {
		t.Fatalf("sent twice: %v", f.sent)
	}
}

func TestQuotaExhaustedSkipsTheModel(t *testing.T) {
	f := newFixture(t)

	ctx := context.Background()
	for i := 0; i < domain.MaxProactivePerDay; i++ {
		if _, err := f.initiatives.Create(ctx, domain.Initiative{
			SentAt: at(9+1, 0), Topic: "t", Message: "m", Status: domain.InitiativePending,
		}); err != nil {
			t.Fatalf("Create: %v", err)
		}
	}

	result, err := f.service.Run(ctx, at(18, 0))
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if result.Reason != ReasonQuotaExhausted {
		t.Fatalf("result = %+v", result)
	}
	if len(f.completion.requests) != 0 {
		t.Fatal("model must not be called at the ceiling")
	}
	if len(f.sent) != 0 {
		t.Fatalf("sent = %v", f.sent)
	}
}

func TestUnansweredInitiativeExpiresAndIsNeverReasked(t *testing.T) {
	f := newFixture(t, llm.CompletionResponse{Text: "SKIP"})
	ctx := context.Background()

	// Sent 25 hours ago: past the 24h expiry.
	old := at(9, 0).Add(-25 * time.Hour)
	id, err := f.initiatives.Create(ctx, domain.Initiative{
		SentAt: old, Topic: "agua", Message: "¿Tomaste agua?", Status: domain.InitiativePending,
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	result, err := f.service.Run(ctx, at(15, 0))
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if result.Expired != 1 {
		t.Fatalf("expired = %d, want 1", result.Expired)
	}

	// It is terminal: no answer, no retry.
	all, err := f.initiatives.ListByDay(ctx, old, zone)
	if err != nil {
		t.Fatalf("ListByDay: %v", err)
	}
	if len(all) != 1 || all[0].ID != id || all[0].Status != domain.InitiativeExpired {
		t.Fatalf("initiatives = %+v", all)
	}
}

func TestModelSkipRecordsNothing(t *testing.T) {
	f := newFixture(t, llm.CompletionResponse{Text: " skip \n"})

	result, err := f.service.Run(context.Background(), at(11, 0))
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if result.Reason != ReasonModelSkip {
		t.Fatalf("result = %+v", result)
	}
	if len(f.sent) != 0 {
		t.Fatalf("sent = %v", f.sent)
	}
	used, _ := f.initiatives.CountByDay(context.Background(), at(11, 0), zone)
	if used != 0 {
		t.Fatalf("quota used = %d", used)
	}
}

func TestMalformedJSONFallsBackToRawText(t *testing.T) {
	f := newFixture(t, llm.CompletionResponse{Text: "¿Cómo te fue en la reunión?"})

	result, err := f.service.Run(context.Background(), at(16, 0))
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if result.Reason != ReasonSent {
		t.Fatalf("result = %+v", result)
	}
	if f.sent[0] != "¿Cómo te fue en la reunión?" {
		t.Fatalf("sent = %v", f.sent)
	}
	if result.Topic != "¿Cómo te fue en la reunión?" {
		t.Fatalf("topic = %q", result.Topic)
	}
}

func TestFailedTickIsRetakenInTheSameWindow(t *testing.T) {
	f := newFixture(t,
		llm.CompletionResponse{Text: `{"topic":"x","message":"hola"}`},
		llm.CompletionResponse{Text: `{"topic":"x","message":"hola"}`},
	)
	ctx := context.Background()

	f.completion.err = errors.New("provider down")
	if _, err := f.service.Run(ctx, at(10, 0)); err == nil {
		t.Fatal("expected error on the first attempt")
	}

	f.completion.err = nil
	result, err := f.service.Run(ctx, at(10, 20))
	if err != nil {
		t.Fatalf("retake: %v", err)
	}
	if result.Reason != ReasonSent {
		t.Fatalf("retake result = %+v", result)
	}
	if len(f.sent) != 1 {
		t.Fatalf("sent = %v", f.sent)
	}
}

func TestDeliveryFailureMarksTheTickFailed(t *testing.T) {
	ctx := context.Background()
	store, err := db.Open(ctx, filepath.Join(t.TempDir(), "test.db"), nil)
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { store.Close() })
	if err := store.Migrate(ctx); err != nil {
		t.Fatalf("Migrate: %v", err)
	}

	completion := &fakeCompletion{responses: []llm.CompletionResponse{
		{Text: `{"topic":"x","message":"hola"}`},
	}}
	service, err := New(Config{
		Prompts:     &fakePrompts{},
		Completion:  completion,
		Messages:    db.NewMessageRepo(store),
		Initiatives: db.NewInitiativeRepo(store),
		Ticks:       db.NewTickRepo(store),
		Outbound:    func(context.Context, string) error { return errors.New("channel down") },
		Location:    zone,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	if _, err := service.Run(ctx, at(12, 0)); err == nil {
		t.Fatal("expected delivery error")
	}

	// Nothing was recorded, so the user did not get a phantom transcript.
	msgs, _ := db.NewMessageRepo(store).ListByDay(ctx, at(12, 0), zone)
	if len(msgs) != 0 {
		t.Fatalf("messages = %+v", msgs)
	}
}

func TestNewRequiresDependencies(t *testing.T) {
	f := newFixture(t)
	base := Config{
		Prompts:     &fakePrompts{},
		Completion:  f.completion,
		Messages:    f.messages,
		Initiatives: f.initiatives,
		Ticks:       f.ticks,
		Outbound:    func(context.Context, string) error { return nil },
		Location:    zone,
	}

	cases := map[string]func(*Config){
		"prompts":     func(c *Config) { c.Prompts = nil },
		"completion":  func(c *Config) { c.Completion = nil },
		"messages":    func(c *Config) { c.Messages = nil },
		"initiatives": func(c *Config) { c.Initiatives = nil },
		"ticks":       func(c *Config) { c.Ticks = nil },
		"outbound":    func(c *Config) { c.Outbound = nil },
		"location":    func(c *Config) { c.Location = nil },
	}
	for name, mutate := range cases {
		cfg := base
		mutate(&cfg)
		if _, err := New(cfg); err == nil {
			t.Fatalf("%s: expected validation error", name)
		}
	}
}

func TestTopicIsTrimmedForLongMessages(t *testing.T) {
	f := newFixture(t, llm.CompletionResponse{Text: strings.Repeat("a", 200)})

	result, err := f.service.Run(context.Background(), at(14, 0))
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len([]rune(result.Topic)) != 80 {
		t.Fatalf("topic length = %d", len([]rune(result.Topic)))
	}
}

func TestRepeatedTopicIsNotSentTwice(t *testing.T) {
	f := newFixture(t,
		llm.CompletionResponse{Text: `{"topic":"trote","message":"¿Fuiste a trotar?"}`},
		llm.CompletionResponse{Text: `{"topic":" Trote ","message":"¿Y el trote de hoy?"}`},
	)
	ctx := context.Background()

	if _, err := f.service.Run(ctx, at(10, 0)); err != nil {
		t.Fatalf("first run: %v", err)
	}
	second, err := f.service.Run(ctx, at(11, 0))
	if err != nil {
		t.Fatalf("second run: %v", err)
	}

	if second.Reason != ReasonDuplicateTopic {
		t.Fatalf("second result = %+v", second)
	}
	if len(f.sent) != 1 {
		t.Fatalf("sent = %v", f.sent)
	}
	used, _ := f.initiatives.CountByDay(ctx, at(11, 0), zone)
	if used != 1 {
		t.Fatalf("quota used = %d", used)
	}
}

func TestDifferentTopicIsSent(t *testing.T) {
	f := newFixture(t,
		llm.CompletionResponse{Text: `{"topic":"trote","message":"¿Fuiste a trotar?"}`},
		llm.CompletionResponse{Text: `{"topic":"agua","message":"¿Tomaste agua?"}`},
	)
	ctx := context.Background()

	if _, err := f.service.Run(ctx, at(10, 0)); err != nil {
		t.Fatalf("first run: %v", err)
	}
	second, err := f.service.Run(ctx, at(11, 0))
	if err != nil {
		t.Fatalf("second run: %v", err)
	}
	if second.Reason != ReasonSent || len(f.sent) != 2 {
		t.Fatalf("second result = %+v, sent = %v", second, f.sent)
	}
}

func TestPreviewDecidesWithoutSideEffects(t *testing.T) {
	f := newFixture(t, llm.CompletionResponse{
		Text: `{"topic":"carnet","message":"¿Ya fuiste a buscar el carnet?"}`,
	})
	ctx := context.Background()

	preview, err := f.service.Preview(ctx, at(18, 0))
	if err != nil {
		t.Fatalf("Preview: %v", err)
	}
	if !preview.WouldSend || preview.Reason != ReasonSent {
		t.Fatalf("preview = %+v", preview)
	}
	if preview.Message != "¿Ya fuiste a buscar el carnet?" {
		t.Fatalf("message = %q", preview.Message)
	}

	// Dry run: nothing was delivered, recorded, claimed or charged to quota.
	if len(f.sent) != 0 {
		t.Fatalf("sent = %v", f.sent)
	}
	msgs, _ := f.messages.ListByDay(ctx, at(18, 0), zone)
	if len(msgs) != 0 {
		t.Fatalf("messages = %+v", msgs)
	}
	used, _ := f.initiatives.CountByDay(ctx, at(18, 0), zone)
	if used != 0 {
		t.Fatalf("quota used = %d", used)
	}
}

func TestTruncatedReplyIsNeverSent(t *testing.T) {
	// A reasoning model can spend the whole cap before finishing the JSON:
	// the raw fallback would otherwise deliver half a JSON as a message.
	f := newFixture(t, llm.CompletionResponse{
		Text:         `{"topic":"recordatorio_carnet","`,
		FinishReason: "length",
		Usage:        llm.Usage{CompletionTokens: 800},
	})
	ctx := context.Background()

	result, err := f.service.Run(ctx, at(10, 0))
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if result.Reason != ReasonTruncated {
		t.Fatalf("result = %+v", result)
	}
	if len(f.sent) != 0 {
		t.Fatalf("truncated reply was sent: %v", f.sent)
	}
	msgs, _ := f.messages.ListByDay(ctx, at(10, 0), zone)
	if len(msgs) != 0 {
		t.Fatalf("truncated reply was recorded: %+v", msgs)
	}
}

func TestPreviewModelSkipSendsNothing(t *testing.T) {
	f := newFixture(t, llm.CompletionResponse{Text: " skip "})

	preview, err := f.service.Preview(context.Background(), at(19, 0))
	if err != nil {
		t.Fatalf("Preview: %v", err)
	}
	if preview.WouldSend || preview.Reason != ReasonModelSkip {
		t.Fatalf("preview = %+v", preview)
	}
	if len(f.sent) != 0 {
		t.Fatalf("sent = %v", f.sent)
	}
}

func TestNoteReplyClosesTheNewestPendingInitiative(t *testing.T) {
	f := newFixture(t, llm.CompletionResponse{Text: `{"topic":"trote","message":"¿Fuiste a trotar?"}`})
	ctx := context.Background()

	if _, err := f.service.Run(ctx, at(10, 0)); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if err := f.service.NoteReply(ctx, at(10, 5)); err != nil {
		t.Fatalf("NoteReply: %v", err)
	}

	recent, err := f.initiatives.Last(ctx, 1)
	if err != nil {
		t.Fatalf("Last: %v", err)
	}
	if recent[0].Status != domain.InitiativeAnswered || recent[0].AnsweredAt == nil {
		t.Fatalf("initiative = %+v", recent[0])
	}
}

func TestNoteReplyWithoutInitiativesIsANoop(t *testing.T) {
	f := newFixture(t)

	if err := f.service.NoteReply(context.Background(), at(10, 0)); err != nil {
		t.Fatalf("NoteReply: %v", err)
	}
}

func TestNoteReplyDoesNotReopenAnsweredOnes(t *testing.T) {
	f := newFixture(t, llm.CompletionResponse{Text: `{"topic":"trote","message":"¿Fuiste?"}`})
	ctx := context.Background()

	if _, err := f.service.Run(ctx, at(10, 0)); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if err := f.service.NoteReply(ctx, at(10, 5)); err != nil {
		t.Fatalf("first NoteReply: %v", err)
	}
	first, _ := f.initiatives.Last(ctx, 1)

	if err := f.service.NoteReply(ctx, at(10, 9)); err != nil {
		t.Fatalf("second NoteReply: %v", err)
	}
	second, _ := f.initiatives.Last(ctx, 1)

	if first[0].AnsweredAt == nil || second[0].AnsweredAt == nil {
		t.Fatal("missing answered_at")
	}
	if !second[0].AnsweredAt.Equal(*first[0].AnsweredAt) {
		t.Fatalf("answered_at moved: %s -> %s", first[0].AnsweredAt, second[0].AnsweredAt)
	}
}
