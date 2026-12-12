package journal

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/carlospereira5/PersonalAssistant/agent/assembly"
	"github.com/carlospereira5/PersonalAssistant/agent/llm"
	"github.com/carlospereira5/PersonalAssistant/internal/db"
	"github.com/carlospereira5/PersonalAssistant/internal/domain"
	"github.com/carlospereira5/PersonalAssistant/internal/files"
)

var zone = time.FixedZone("ART", -3*60*60)

// dayAt builds a local instant on 2026-03-10 (a Tuesday).
func dayAt(hour, minute int) time.Time {
	return time.Date(2026, 3, 10, hour, minute, 0, 0, zone)
}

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

type store struct {
	store *db.Store
}

func newStore(t *testing.T) *db.Store {
	t.Helper()
	ctx := context.Background()
	handle, err := db.Open(ctx, filepath.Join(t.TempDir(), "test.db"), nil)
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { handle.Close() })
	if err := handle.Migrate(ctx); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	return handle
}

func seedMessages(t *testing.T, repo *db.MessageRepo, at time.Time, contents ...string) {
	t.Helper()
	for i, content := range contents {
		role := domain.RoleUser
		if i%2 == 1 {
			role = domain.RoleAgent
		}
		if _, err := repo.Append(context.Background(), domain.Message{
			At: at.Add(time.Duration(i) * time.Hour), Role: role, Content: content, Mode: domain.ModeReactive,
		}); err != nil {
			t.Fatalf("Append: %v", err)
		}
	}
}

func newDaily(t *testing.T, completion *fakeCompletion) (*Daily, *db.MessageRepo, *db.DiaryRepo) {
	t.Helper()
	handle := newStore(t)
	messages := db.NewMessageRepo(handle)
	diary := db.NewDiaryRepo(handle)

	daily, err := NewDaily(DailyConfig{
		Prompts:    &fakePrompts{system: "SISTEMA"},
		Completion: completion,
		Messages:   messages,
		Diary:      diary,
		Ticks:      db.NewTickRepo(handle),
		Location:   zone,
		Now:        func() time.Time { return dayAt(23, 59) },
	})
	if err != nil {
		t.Fatalf("NewDaily: %v", err)
	}
	return daily, messages, diary
}

func TestDailyClosesTheDay(t *testing.T) {
	completion := &fakeCompletion{responses: []llm.CompletionResponse{
		{Text: `{"summary":"Fui al médico y compré pan.","highlights":["Turno médico","Compras"]}`},
	}}
	daily, messages, diary := newDaily(t, completion)
	seedMessages(t, messages, dayAt(10, 0), "mensaje uno", "respuesta uno")

	result, err := daily.Run(context.Background(), dayAt(23, 59))
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if result.Reason != ReasonJournaled || result.Messages != 2 {
		t.Fatalf("result = %+v", result)
	}

	entry, err := diary.Get(context.Background(), dayAt(23, 59), zone)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if entry.Summary != "Fui al médico y compré pan." {
		t.Fatalf("summary = %q", entry.Summary)
	}
	if len(entry.Highlights) != 2 {
		t.Fatalf("highlights = %v", entry.Highlights)
	}
	if len(entry.SourceIDs) != 2 {
		t.Fatalf("source ids = %v", entry.SourceIDs)
	}

	// Second run in the same day is a no-op, not a second entry.
	again, err := daily.Run(context.Background(), dayAt(23, 59))
	if err != nil {
		t.Fatalf("Run again: %v", err)
	}
	if again.Reason != ReasonAlreadyRan {
		t.Fatalf("second run = %+v", again)
	}
	if len(completion.requests) != 1 {
		t.Fatalf("model called %d times", len(completion.requests))
	}
	if got := completion.requests[0].MaxTokens; got != maxTokensDaily {
		t.Fatalf("max tokens = %d, want %d", got, maxTokensDaily)
	}

	entries, err := diary.ListRange(context.Background(), dayAt(0, 0), dayAt(0, 0).AddDate(0, 0, 1), zone)
	if err != nil {
		t.Fatalf("ListRange: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("entries = %d, want 1", len(entries))
	}
}

func TestDailyEmptyDayRecordsAbsenceWithoutInference(t *testing.T) {
	completion := &fakeCompletion{}
	daily, _, diary := newDaily(t, completion)

	result, err := daily.Run(context.Background(), dayAt(23, 59))
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if result.Reason != ReasonEmptyDay {
		t.Fatalf("result = %+v", result)
	}
	if len(completion.requests) != 0 {
		t.Fatal("an empty day must not cost an inference")
	}

	entry, err := diary.Get(context.Background(), dayAt(12, 0), zone)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if entry.Summary != noActivity {
		t.Fatalf("summary = %q", entry.Summary)
	}
}

func TestDailyRegenerateReplacesTheEntry(t *testing.T) {
	completion := &fakeCompletion{responses: []llm.CompletionResponse{
		{Text: `{"summary":"primera versión","highlights":["a"]}`},
		{Text: `{"summary":"segunda versión","highlights":["b"]}`},
	}}
	daily, messages, diary := newDaily(t, completion)
	seedMessages(t, messages, dayAt(9, 0), "hola")

	if _, err := daily.Run(context.Background(), dayAt(23, 59)); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if _, err := daily.Regenerate(context.Background(), dayAt(23, 59)); err != nil {
		t.Fatalf("Regenerate: %v", err)
	}

	entry, err := diary.Get(context.Background(), dayAt(23, 59), zone)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if entry.Summary != "segunda versión" {
		t.Fatalf("summary = %q", entry.Summary)
	}

	entries, err := diary.ListRange(context.Background(), dayAt(0, 0), dayAt(0, 0).AddDate(0, 0, 1), zone)
	if err != nil {
		t.Fatalf("ListRange: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("entries = %d, want 1", len(entries))
	}
}

func TestDailyDerivesHighlightWhenModelOmitsIt(t *testing.T) {
	completion := &fakeCompletion{responses: []llm.CompletionResponse{
		{Text: `{"summary":"Fui al médico.\nVolví cansado."}`},
	}}
	daily, messages, diary := newDaily(t, completion)
	seedMessages(t, messages, dayAt(9, 0), "hola")

	if _, err := daily.Run(context.Background(), dayAt(23, 59)); err != nil {
		t.Fatalf("Run: %v", err)
	}

	entry, err := diary.Get(context.Background(), dayAt(23, 59), zone)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if len(entry.Highlights) != 1 || entry.Highlights[0] != "Fui al médico." {
		t.Fatalf("highlights = %v", entry.Highlights)
	}
}

func TestDailyFailureReleasesTheWindow(t *testing.T) {
	completion := &fakeCompletion{
		responses: []llm.CompletionResponse{
			{Text: `{"summary":"ok"}`},
			{Text: `{"summary":"ok"}`},
		},
		err: errors.New("provider down"),
	}
	daily, messages, _ := newDaily(t, completion)
	seedMessages(t, messages, dayAt(9, 0), "hola")

	if _, err := daily.Run(context.Background(), dayAt(23, 59)); err == nil {
		t.Fatal("expected error")
	}

	completion.err = nil
	result, err := daily.Run(context.Background(), dayAt(23, 59))
	if err != nil {
		t.Fatalf("retake: %v", err)
	}
	if result.Reason != ReasonJournaled {
		t.Fatalf("result = %+v", result)
	}
}

// --- weekly ----------------------------------------------------------------

type weeklyFixture struct {
	weekly     *Weekly
	completion *fakeCompletion
	store      *db.Store
	profile    string
	sent       []string
}

const oldProfile = "El usuario vive en Buenos Aires.\n"

func newWeekly(t *testing.T, responses ...llm.CompletionResponse) *weeklyFixture {
	t.Helper()
	handle := newStore(t)
	profilePath := filepath.Join(t.TempDir(), "USER.md")
	if err := files.SaveAtomic(profilePath, oldProfile); err != nil {
		t.Fatalf("SaveAtomic: %v", err)
	}

	f := &weeklyFixture{
		completion: &fakeCompletion{responses: responses},
		store:      handle,
		profile:    profilePath,
	}

	weekly, err := NewWeekly(WeeklyConfig{
		Prompts:     &fakePrompts{system: "SISTEMA"},
		Completion:  f.completion,
		Diary:       db.NewDiaryRepo(handle),
		Tasks:       db.NewTaskRepo(handle),
		Profiles:    db.NewProfileRepo(handle),
		Ticks:       db.NewTickRepo(handle),
		ProfilePath: profilePath,
		Location:    zone,
		Now:         func() time.Time { return dayAt(20, 0) },
		Outbound: func(_ context.Context, text string) error {
			f.sent = append(f.sent, text)
			return nil
		},
	})
	if err != nil {
		t.Fatalf("NewWeekly: %v", err)
	}
	f.weekly = weekly
	return f
}

func TestWeeklyDeliversReportAndUpdatesProfileWithVersion(t *testing.T) {
	const nextProfile = oldProfile + "Le interesa la escalada.\n"
	f := newWeekly(t, llm.CompletionResponse{Text: `{
		"report": "Cerraste 2 tareas y dejaste 1 colgada.",
		"profile_changes": [{"change": "agregar interés por la escalada", "evidence": "lo mencionó el martes y el jueves"}],
		"user_md": "El usuario vive en Buenos Aires.\nLe interesa la escalada.\n"
	}`})

	result, err := f.weekly.Run(context.Background(), dayAt(20, 0))
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if result.Reason != ReasonReconciled || !result.ProfileUpdated {
		t.Fatalf("result = %+v", result)
	}
	if len(f.sent) != 1 || f.sent[0] != "Cerraste 2 tareas y dejaste 1 colgada." {
		t.Fatalf("sent = %v", f.sent)
	}

	content, err := files.Load(f.profile)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if content != nextProfile {
		t.Fatalf("profile = %q", content)
	}

	versions, err := db.NewProfileRepo(f.store).List(context.Background(), 10)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(versions) != 1 || versions[0].Content != oldProfile {
		t.Fatalf("versions = %+v, want the replaced profile", versions)
	}

	// Same week: idempotent.
	again, err := f.weekly.Run(context.Background(), dayAt(20, 0).AddDate(0, 0, 2))
	if err != nil {
		t.Fatalf("Run again: %v", err)
	}
	if again.Reason != ReasonAlreadyRan {
		t.Fatalf("second run = %+v", again)
	}
	if len(f.sent) != 1 {
		t.Fatalf("report delivered twice: %v", f.sent)
	}
}

func TestWeeklyRejectsProfileChangeWithoutEvidence(t *testing.T) {
	f := newWeekly(t, llm.CompletionResponse{Text: `{
		"report": "Semana tranquila.",
		"profile_changes": [{"change": "agregar algo", "evidence": ""}],
		"user_md": "contenido inventado"
	}`})

	result, err := f.weekly.Run(context.Background(), dayAt(20, 0))
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if result.ProfileUpdated {
		t.Fatal("profile must not change without evidence")
	}

	content, _ := files.Load(f.profile)
	if content != oldProfile {
		t.Fatalf("profile = %q", content)
	}
	versions, _ := db.NewProfileRepo(f.store).List(context.Background(), 10)
	if len(versions) != 0 {
		t.Fatalf("versions = %d, want 0", len(versions))
	}
	if len(f.sent) != 1 {
		t.Fatal("the report must still be delivered")
	}
}

func TestWeeklyIgnoresUnchangedProfile(t *testing.T) {
	f := newWeekly(t, llm.CompletionResponse{Text: `{
		"report": "Sin cambios.",
		"profile_changes": [{"change": "x", "evidence": "y"}],
		"user_md": "El usuario vive en Buenos Aires.\n"
	}`})

	result, err := f.weekly.Run(context.Background(), dayAt(20, 0))
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if result.ProfileUpdated {
		t.Fatal("identical profile must not be rewritten")
	}
}

func TestWeeklyRollbackRestoresThePreviousProfile(t *testing.T) {
	const nextProfile = oldProfile + "Le interesa la escalada.\n"
	f := newWeekly(t, llm.CompletionResponse{Text: `{
		"report": "ok",
		"profile_changes": [{"change": "escalada", "evidence": "diario"}],
		"user_md": "El usuario vive en Buenos Aires.\nLe interesa la escalada.\n"
	}`})

	if _, err := f.weekly.Run(context.Background(), dayAt(20, 0)); err != nil {
		t.Fatalf("Run: %v", err)
	}

	restored, err := f.weekly.Rollback(context.Background())
	if err != nil {
		t.Fatalf("Rollback: %v", err)
	}
	if restored != oldProfile {
		t.Fatalf("restored = %q", restored)
	}

	content, _ := files.Load(f.profile)
	if content != oldProfile {
		t.Fatalf("profile = %q", content)
	}

	// The rollback itself was versioned, so it can be undone.
	versions, _ := db.NewProfileRepo(f.store).List(context.Background(), 10)
	if len(versions) != 2 {
		t.Fatalf("versions = %d, want 2", len(versions))
	}
	if versions[0].Content != nextProfile {
		t.Fatalf("latest version = %q, want the rolled-back content", versions[0].Content)
	}
}

func TestWeeklyRollbackWithoutVersionsFails(t *testing.T) {
	f := newWeekly(t)
	if _, err := f.weekly.Rollback(context.Background()); err == nil {
		t.Fatal("expected error")
	}
}

func TestWeeklyFlagsAbandonedTasksWithoutTouchingThem(t *testing.T) {
	f := newWeekly(t, llm.CompletionResponse{Text: `{"report":"ok"}`})

	late := dayAt(12, 0).AddDate(0, 0, -10)
	id, err := db.NewTaskRepo(f.store).Create(context.Background(), "llamar al banco", &late, "")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	result, err := f.weekly.Run(context.Background(), dayAt(20, 0))
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(result.Abandoned) != 1 || result.Abandoned[0].ID != id {
		t.Fatalf("abandoned = %+v", result.Abandoned)
	}

	task, err := db.NewTaskRepo(f.store).GetByID(context.Background(), id)
	if err != nil {
		t.Fatalf("GetByID: %v", err)
	}
	if task.Status != domain.TaskPending {
		t.Fatalf("status = %s, the reconciliation must not touch tasks", task.Status)
	}
}

func TestWeekStartIsMonday(t *testing.T) {
	// 2026-03-10 is a Tuesday; the window is Monday 2026-03-09.
	monday := weekStart(dayAt(20, 0), zone)
	if monday.Format("2006-01-02 Mon") != "2026-03-09 Mon" {
		t.Fatalf("weekStart = %s", monday)
	}
	if sunday := weekStart(dayAt(20, 0).AddDate(0, 0, 5), zone); !sunday.Equal(monday) {
		t.Fatalf("Sunday belongs to the same week: %s", sunday)
	}
	if next := weekStart(dayAt(20, 0).AddDate(0, 0, 7), zone); !next.Equal(monday.AddDate(0, 0, 7)) {
		t.Fatalf("next week = %s", next)
	}
}

func TestPathologicalEmptyWeeklyOutputSendsNothing(t *testing.T) {
	f := newWeekly(t, llm.CompletionResponse{Text: strings.Repeat(" ", 10)})
	if _, err := f.weekly.Run(context.Background(), dayAt(20, 0)); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(f.sent) != 0 {
		t.Fatalf("sent = %v", f.sent)
	}
}

func TestDailyStoresCleanTimeline(t *testing.T) {
	completion := &fakeCompletion{responses: []llm.CompletionResponse{
		{Text: `{"summary":"Día completo.","highlights":["Banco"],"timeline":[` +
			`{"at":"15:04","text":" fue al banco "},` +
			`{"at":"25:99","text":"hora inventada"},` +
			`{"at":"9:05","text":"salió del trabajo"},` +
			`{"at":"","text":"sin hora"},` +
			`{"at":"13:41","text":""}]}`},
	}}
	daily, messages, diary := newDaily(t, completion)
	seedMessages(t, messages, dayAt(9, 0), "sali", "ok")

	if _, err := daily.Run(context.Background(), dayAt(23, 59)); err != nil {
		t.Fatalf("Run: %v", err)
	}

	entry, err := diary.Get(context.Background(), dayAt(23, 59), zone)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	want := []domain.TimelinePoint{
		{At: "09:05", Text: "salió del trabajo"},
		{At: "15:04", Text: "fue al banco"},
	}
	if len(entry.Timeline) != len(want) {
		t.Fatalf("timeline = %+v, want %+v", entry.Timeline, want)
	}
	for i := range want {
		if entry.Timeline[i] != want[i] {
			t.Fatalf("point %d = %+v, want %+v", i, entry.Timeline[i], want[i])
		}
	}
}

func TestDailyCapsTimeline(t *testing.T) {
	points := make([]string, 0, 15)
	for i := 0; i < 15; i++ {
		points = append(points, fmt.Sprintf(`{"at":"%02d:00","text":"hito %d"}`, i, i))
	}
	completion := &fakeCompletion{responses: []llm.CompletionResponse{
		{Text: `{"summary":"Día.","highlights":["x"],"timeline":[` + strings.Join(points, ",") + `]}`},
	}}
	daily, messages, diary := newDaily(t, completion)
	seedMessages(t, messages, dayAt(9, 0), "hola", "ok")

	if _, err := daily.Run(context.Background(), dayAt(23, 59)); err != nil {
		t.Fatalf("Run: %v", err)
	}
	entry, err := diary.Get(context.Background(), dayAt(23, 59), zone)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if len(entry.Timeline) != maxTimeline {
		t.Fatalf("timeline = %d points, want the cap %d", len(entry.Timeline), maxTimeline)
	}
	if entry.Timeline[0].At != "00:00" {
		t.Fatalf("cap dropped the earliest points: first = %+v", entry.Timeline[0])
	}
}
