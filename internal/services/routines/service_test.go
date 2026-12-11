package routines

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	charm "github.com/charmbracelet/log"

	"github.com/carlospereira5/PersonalAssistant/agent/assembly"
	"github.com/carlospereira5/PersonalAssistant/agent/llm"
	"github.com/carlospereira5/PersonalAssistant/internal/db"
	"github.com/carlospereira5/PersonalAssistant/internal/domain"
)

func testLoc() *time.Location { return time.FixedZone("TEST", -3*60*60) }

type fakePrompts struct {
	prompt string
	err    error
	built  []assembly.RoutineBrief
}

func (f *fakePrompts) BuildRoutine(_ context.Context, _ time.Time, brief assembly.RoutineBrief) (string, error) {
	f.built = append(f.built, brief)
	if f.err != nil {
		return "", f.err
	}
	return f.prompt, nil
}

type fakeCompletion struct {
	resp     llm.CompletionResponse
	err      error
	calls    int
	gotTools []llm.ToolDef
}

func (f *fakeCompletion) Complete(_ context.Context, req llm.CompletionRequest) (llm.CompletionResponse, error) {
	f.calls++
	f.gotTools = req.Tools
	if f.err != nil {
		return llm.CompletionResponse{}, f.err
	}
	return f.resp, nil
}

type sentRecorder struct {
	err   error
	texts []string
}

func (r *sentRecorder) send(_ context.Context, text string) error {
	if r.err != nil {
		return r.err
	}
	r.texts = append(r.texts, text)
	return nil
}

type env struct {
	svc        *Service
	routines   *db.RoutineRepo
	messages   *db.MessageRepo
	prompts    *fakePrompts
	completion *fakeCompletion
	rec        *sentRecorder
}

func newEnv(t *testing.T, loc *time.Location, now time.Time, completion *fakeCompletion) *env {
	t.Helper()
	ctx := context.Background()

	path := filepath.Join(t.TempDir(), "test.db")
	store, err := db.Open(ctx, path, charm.NewWithOptions(nil, charm.Options{Level: charm.FatalLevel}))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { store.Close() })
	if err := store.Migrate(ctx); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	routines := db.NewRoutineRepo(store)
	messages := db.NewMessageRepo(store)
	prompts := &fakePrompts{prompt: "SYSTEM"}
	rec := &sentRecorder{}

	svc, err := New(Config{
		Prompts:    prompts,
		Completion: completion,
		Routines:   routines,
		Messages:   messages,
		Outbound:   rec.send,
		Location:   loc,
		Now:        func() time.Time { return now },
		Logger:     charm.NewWithOptions(nil, charm.Options{Level: charm.FatalLevel}),
	})
	if err != nil {
		t.Fatalf("new service: %v", err)
	}

	return &env{
		svc: svc, routines: routines, messages: messages,
		prompts: prompts, completion: completion, rec: rec,
	}
}

func TestValidateCron(t *testing.T) {
	loc := testLoc()
	from := time.Date(2026, 3, 10, 0, 0, 0, 0, loc)

	accepted := []string{
		"0 9 * * *", "0 * * * *", "0 8 * * 1-5",
		"0 8,9,10 * * *", "@daily", "0 */2 * * *", "0 9 * * 1",
	}
	for _, expr := range accepted {
		if err := Validate(expr, loc, from); err != nil {
			t.Errorf("Validate(%q) = %v, want nil", expr, err)
		}
	}

	rejected := []string{
		"* * * * *", "*/15 * * * *", "*/30 * * * *",
		"0 25 * * *", "@every 1h", "garbage",
	}
	for _, expr := range rejected {
		if err := Validate(expr, loc, from); err == nil {
			t.Errorf("Validate(%q) = nil, want error", expr)
		}
	}
}

func TestIsDue(t *testing.T) {
	loc := testLoc()
	sched, err := parseSchedule("0 9 * * *", loc)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}

	at := func(h, m int) time.Time { return time.Date(2026, 3, 10, h, m, 0, 0, loc) }

	if !isDue(sched, at(9, 0)) {
		t.Fatal("09:00 should be due")
	}
	if isDue(sched, at(9, 1)) {
		t.Fatal("09:01 should not be due")
	}
	if isDue(sched, at(8, 59)) {
		t.Fatal("08:59 should not be due")
	}
}

func TestRunSendsOncePerWindow(t *testing.T) {
	loc := testLoc()
	ctx := context.Background()
	fixedNow := time.Date(2026, 3, 10, 9, 0, 5, 0, loc)

	completion := &fakeCompletion{resp: llm.CompletionResponse{
		Text: "Avena con frutas", FinishReason: "stop",
	}}
	e := newEnv(t, loc, fixedNow, completion)

	id, err := e.routines.Insert(ctx, domain.Routine{
		Name: "desayunos", CronExpr: "0 9 * * *", Prompt: "desayunos saludables",
		CreatedAt: time.Date(2026, 3, 1, 0, 0, 0, 0, loc),
	})
	if err != nil {
		t.Fatalf("insert routine: %v", err)
	}

	res, err := e.svc.Run(ctx, fixedNow)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if res.Sent != 1 || res.Due != 1 {
		t.Fatalf("result = %+v, want 1 due and 1 sent", res)
	}
	if len(e.rec.texts) != 1 || e.rec.texts[0] != "Avena con frutas" {
		t.Fatalf("sent = %v, want one message", e.rec.texts)
	}
	if completion.calls != 1 {
		t.Fatalf("completion calls = %d, want 1", completion.calls)
	}
	if len(completion.gotTools) != 1 || completion.gotTools[0].ServerTool != llm.ServerToolWebSearch {
		t.Fatalf("tools = %+v, want web search server tool", completion.gotTools)
	}
	if len(e.prompts.built) != 1 || e.prompts.built[0].Name != "desayunos" {
		t.Fatalf("brief = %+v, want the routine brief", e.prompts.built)
	}

	msgs, err := e.messages.ListByDay(ctx, fixedNow, loc)
	if err != nil {
		t.Fatalf("list messages: %v", err)
	}
	if len(msgs) != 1 || msgs[0].Role != domain.RoleAgent || msgs[0].Content != "Avena con frutas" {
		t.Fatalf("recorded messages = %+v", msgs)
	}

	// Same minute, second tick: the window already ran, no second inference.
	res, err = e.svc.Run(ctx, fixedNow.Add(20*time.Second))
	if err != nil {
		t.Fatalf("second run: %v", err)
	}
	if res.Sent != 0 || completion.calls != 1 {
		t.Fatalf("second run sent=%d calls=%d, want 0 and 1", res.Sent, completion.calls)
	}

	claimed, err := e.routines.Claim(ctx, id, fixedNow.Truncate(time.Minute))
	if err != nil {
		t.Fatalf("claim: %v", err)
	}
	if claimed {
		t.Fatal("window still claimable after a successful run")
	}
}

func TestRunNotDue(t *testing.T) {
	loc := testLoc()
	ctx := context.Background()
	fixedNow := time.Date(2026, 3, 10, 10, 0, 0, 0, loc)

	completion := &fakeCompletion{resp: llm.CompletionResponse{Text: "x", FinishReason: "stop"}}
	e := newEnv(t, loc, fixedNow, completion)
	if _, err := e.routines.Insert(ctx, domain.Routine{
		Name: "desayunos", CronExpr: "0 9 * * *", Prompt: "p",
		CreatedAt: time.Date(2026, 3, 1, 0, 0, 0, 0, loc),
	}); err != nil {
		t.Fatalf("insert: %v", err)
	}

	res, err := e.svc.Run(ctx, fixedNow)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if res.Sent != 0 || res.Due != 0 || completion.calls != 0 {
		t.Fatalf("result = %+v calls=%d, want nothing due", res, completion.calls)
	}
}

func TestRunTruncatedIsNotSentButClosesWindow(t *testing.T) {
	loc := testLoc()
	ctx := context.Background()
	fixedNow := time.Date(2026, 3, 10, 9, 0, 5, 0, loc)

	completion := &fakeCompletion{resp: llm.CompletionResponse{Text: "mitad", FinishReason: "length"}}
	e := newEnv(t, loc, fixedNow, completion)
	id, err := e.routines.Insert(ctx, domain.Routine{
		Name: "desayunos", CronExpr: "0 9 * * *", Prompt: "p",
		CreatedAt: time.Date(2026, 3, 1, 0, 0, 0, 0, loc),
	})
	if err != nil {
		t.Fatalf("insert: %v", err)
	}

	res, err := e.svc.Run(ctx, fixedNow)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if res.Sent != 0 || len(e.rec.texts) != 0 {
		t.Fatalf("truncated reply was sent: %+v %v", res, e.rec.texts)
	}

	claimed, err := e.routines.Claim(ctx, id, fixedNow.Truncate(time.Minute))
	if err != nil {
		t.Fatalf("claim: %v", err)
	}
	if claimed {
		t.Fatal("truncated window should be closed, not retried")
	}
}

func TestCatchUpRunsLatestMissedOnce(t *testing.T) {
	loc := testLoc()
	ctx := context.Background()
	fixedNow := time.Date(2026, 3, 10, 11, 0, 0, 0, loc)

	completion := &fakeCompletion{resp: llm.CompletionResponse{Text: "Avena", FinishReason: "stop"}}
	e := newEnv(t, loc, fixedNow, completion)
	if _, err := e.routines.Insert(ctx, domain.Routine{
		Name: "desayunos", CronExpr: "0 9 * * *", Prompt: "p",
		CreatedAt: time.Date(2026, 3, 1, 0, 0, 0, 0, loc),
	}); err != nil {
		t.Fatalf("insert: %v", err)
	}

	res, err := e.svc.CatchUp(ctx, fixedNow)
	if err != nil {
		t.Fatalf("catch up: %v", err)
	}
	if res.Sent != 1 || len(e.rec.texts) != 1 {
		t.Fatalf("catch up result = %+v, want one recovered run", res)
	}

	// A second catch-up must not repeat the recovered window.
	res, err = e.svc.CatchUp(ctx, fixedNow)
	if err != nil {
		t.Fatalf("second catch up: %v", err)
	}
	if res.Sent != 0 || len(e.rec.texts) != 1 {
		t.Fatalf("second catch up sent again: %+v", res)
	}
}

func TestRunStopsAfterEndsAt(t *testing.T) {
	loc := testLoc()
	ctx := context.Background()
	day1 := time.Date(2026, 3, 10, 9, 0, 5, 0, loc)

	completion := &fakeCompletion{resp: llm.CompletionResponse{Text: "carnet", FinishReason: "stop"}}
	e := newEnv(t, loc, day1, completion)

	ends := time.Date(2026, 3, 10, 9, 0, 0, 0, loc)
	if _, err := e.routines.Insert(ctx, domain.Routine{
		Name: "one-off", CronExpr: "0 9 * * *", Prompt: "recordatorio",
		Status: domain.RoutineActive, CreatedAt: time.Date(2026, 3, 1, 0, 0, 0, 0, loc),
		EndsAt: &ends,
	}); err != nil {
		t.Fatalf("insert: %v", err)
	}

	res, err := e.svc.Run(ctx, day1)
	if err != nil {
		t.Fatalf("run day1: %v", err)
	}
	if res.Sent != 1 || completion.calls != 1 {
		t.Fatalf("day1 result = %+v calls=%d, want the one-off to fire", res, completion.calls)
	}

	res, err = e.svc.Run(ctx, day1.AddDate(0, 0, 1))
	if err != nil {
		t.Fatalf("run day2: %v", err)
	}
	if res.Sent != 0 || res.Due != 0 || completion.calls != 1 {
		t.Fatalf("day2 result = %+v calls=%d, want it skipped after ends_at", res, completion.calls)
	}
}

func TestCatchUpSkipsMissedWindowAfterEndsAt(t *testing.T) {
	loc := testLoc()
	ctx := context.Background()
	fixedNow := time.Date(2026, 3, 10, 11, 0, 0, 0, loc)

	completion := &fakeCompletion{resp: llm.CompletionResponse{Text: "x", FinishReason: "stop"}}
	e := newEnv(t, loc, fixedNow, completion)

	ends := time.Date(2026, 3, 10, 8, 30, 0, 0, loc)
	if _, err := e.routines.Insert(ctx, domain.Routine{
		Name: "vencida", CronExpr: "0 9 * * *", Prompt: "p",
		Status: domain.RoutineActive, CreatedAt: time.Date(2026, 3, 1, 0, 0, 0, 0, loc),
		EndsAt: &ends,
	}); err != nil {
		t.Fatalf("insert: %v", err)
	}

	res, err := e.svc.CatchUp(ctx, fixedNow)
	if err != nil {
		t.Fatalf("catch up: %v", err)
	}
	if res.Due != 0 || res.Sent != 0 || completion.calls != 0 {
		t.Fatalf("catch up = %+v calls=%d, want the window after ends_at skipped", res, completion.calls)
	}
}

func TestCatchUpRecoversOneOffWindow(t *testing.T) {
	loc := testLoc()
	ctx := context.Background()
	fixedNow := time.Date(2026, 3, 10, 11, 0, 0, 0, loc)

	completion := &fakeCompletion{resp: llm.CompletionResponse{Text: "carnet", FinishReason: "stop"}}
	e := newEnv(t, loc, fixedNow, completion)

	ends := time.Date(2026, 3, 10, 9, 0, 0, 0, loc)
	if _, err := e.routines.Insert(ctx, domain.Routine{
		Name: "one-off", CronExpr: "0 9 * * *", Prompt: "p",
		Status: domain.RoutineActive, CreatedAt: time.Date(2026, 3, 1, 0, 0, 0, 0, loc),
		EndsAt: &ends,
	}); err != nil {
		t.Fatalf("insert: %v", err)
	}

	res, err := e.svc.CatchUp(ctx, fixedNow)
	if err != nil {
		t.Fatalf("catch up: %v", err)
	}
	if res.Sent != 1 || len(e.rec.texts) != 1 {
		t.Fatalf("catch up = %+v texts=%v, want the one-off window recovered", res, e.rec.texts)
	}
}
