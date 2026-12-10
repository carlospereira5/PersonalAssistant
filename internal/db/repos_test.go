package db

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/carlospereira5/PersonalAssistant/internal/domain"
)

var testLoc = time.FixedZone("TEST", -3*60*60)

func mustCreateTask(t *testing.T, repo *TaskRepo, name string, deadline *time.Time) int64 {
	t.Helper()
	id, err := repo.Create(context.Background(), name, deadline, "")
	if err != nil {
		t.Fatalf("create task %q: %v", name, err)
	}
	return id
}

func TestMessageRepoDayBoundaries(t *testing.T) {
	store := newTestStore(t)
	repo := NewMessageRepo(store)
	ctx := context.Background()

	day := time.Date(2026, 3, 10, 12, 0, 0, 0, testLoc)
	late := time.Date(2026, 3, 10, 23, 59, 0, 0, testLoc)
	nextDay := time.Date(2026, 3, 11, 0, 1, 0, 0, testLoc)

	for _, at := range []time.Time{late, nextDay} {
		if _, err := repo.Append(ctx, domain.Message{
			At: at, Role: domain.RoleUser, Content: at.Format(time.RFC3339), Mode: domain.ModeReactive,
		}); err != nil {
			t.Fatalf("append: %v", err)
		}
	}

	got, err := repo.ListByDay(ctx, day, testLoc)
	if err != nil {
		t.Fatalf("list by day: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("got %d messages, want 1", len(got))
	}
	if !got[0].At.Equal(late.UTC()) {
		t.Fatalf("got %s, want %s", got[0].At, late.UTC())
	}
	if got[0].Role != domain.RoleUser || got[0].Mode != domain.ModeReactive {
		t.Fatalf("round trip lost role/mode: %+v", got[0])
	}
}

func TestMessageRepoListSince(t *testing.T) {
	store := newTestStore(t)
	repo := NewMessageRepo(store)
	ctx := context.Background()

	base := time.Date(2026, 3, 10, 9, 0, 0, 0, testLoc)
	for i := range 3 {
		if _, err := repo.Append(ctx, domain.Message{
			At: base.Add(time.Duration(i) * time.Hour), Role: domain.RoleUser, Content: "x",
		}); err != nil {
			t.Fatalf("append: %v", err)
		}
	}

	got, err := repo.ListSince(ctx, base.Add(time.Hour))
	if err != nil {
		t.Fatalf("list since: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("got %d messages, want 2", len(got))
	}
}

func TestTaskRepoNullableDeadline(t *testing.T) {
	store := newTestStore(t)
	repo := NewTaskRepo(store)
	ctx := context.Background()

	id := mustCreateTask(t, repo, "call the dentist", nil)

	task, err := repo.GetByID(ctx, id)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if task.Deadline != nil {
		t.Fatalf("deadline = %v, want nil", task.Deadline)
	}
	if task.Status != domain.TaskPending {
		t.Fatalf("status = %q, want PENDING", task.Status)
	}
}

func TestTaskRepoRangeAndOverdue(t *testing.T) {
	store := newTestStore(t)
	repo := NewTaskRepo(store)
	ctx := context.Background()

	now := time.Date(2026, 3, 10, 12, 0, 0, 0, testLoc)
	within := now.Add(48 * time.Hour)
	past := now.Add(-24 * time.Hour)

	mustCreateTask(t, repo, "dentro de rango", &within)
	overdueID := mustCreateTask(t, repo, "vencida", &past)
	mustCreateTask(t, repo, "sin fecha", nil)

	inRange, err := repo.ListRange(ctx, now, now.Add(72*time.Hour))
	if err != nil {
		t.Fatalf("list range: %v", err)
	}
	if len(inRange) != 1 || inRange[0].Name != "dentro de rango" {
		t.Fatalf("unexpected range result: %+v", inRange)
	}

	overdue, err := repo.ListOverdue(ctx, now)
	if err != nil {
		t.Fatalf("list overdue: %v", err)
	}
	if len(overdue) != 1 || overdue[0].ID != overdueID {
		t.Fatalf("unexpected overdue result: %+v", overdue)
	}

	if err := repo.UpdateStatus(ctx, overdueID, domain.TaskDone); err != nil {
		t.Fatalf("update status: %v", err)
	}
	overdue, err = repo.ListOverdue(ctx, now)
	if err != nil {
		t.Fatalf("list overdue after done: %v", err)
	}
	if len(overdue) != 0 {
		t.Fatalf("done task still overdue: %+v", overdue)
	}
}

func TestTaskRepoNotFound(t *testing.T) {
	store := newTestStore(t)
	repo := NewTaskRepo(store)
	ctx := context.Background()

	if _, err := repo.GetByID(ctx, 404); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("get missing: err = %v, want ErrNotFound", err)
	}
	if err := repo.Delete(ctx, 404); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("delete missing: err = %v, want ErrNotFound", err)
	}
}

func TestInitiativeRepoQuotaAndExpiry(t *testing.T) {
	store := newTestStore(t)
	repo := NewInitiativeRepo(store)
	ctx := context.Background()

	now := time.Date(2026, 3, 10, 9, 0, 0, 0, testLoc)
	oldID, err := repo.Create(ctx, domain.Initiative{
		SentAt: now.Add(-25 * time.Hour), Topic: "old", Message: "old",
	})
	if err != nil {
		t.Fatalf("create old: %v", err)
	}
	newID, err := repo.Create(ctx, domain.Initiative{
		SentAt: now, Topic: "new", Message: "new",
	})
	if err != nil {
		t.Fatalf("create new: %v", err)
	}

	count, err := repo.CountByDay(ctx, now, testLoc)
	if err != nil {
		t.Fatalf("count by day: %v", err)
	}
	if count != 1 {
		t.Fatalf("count = %d, want 1 (only today's initiative)", count)
	}

	expired, err := repo.ExpireOlderThan(ctx, now.Add(-24*time.Hour))
	if err != nil {
		t.Fatalf("expire: %v", err)
	}
	if expired != 1 {
		t.Fatalf("expired = %d, want 1", expired)
	}

	if err := repo.MarkAnswered(ctx, newID, now.Add(time.Hour)); err != nil {
		t.Fatalf("mark answered: %v", err)
	}

	day, err := repo.ListByDay(ctx, now, testLoc)
	if err != nil {
		t.Fatalf("list by day: %v", err)
	}
	if len(day) != 1 || day[0].ID != newID {
		t.Fatalf("unexpected day result: %+v", day)
	}
	if day[0].Status != domain.InitiativeAnswered || day[0].AnsweredAt == nil {
		t.Fatalf("answered initiative not persisted: %+v", day[0])
	}

	// The old initiative is expired and must never be re-asked.
	var status string
	if err := store.QueryRowContext(ctx,
		`SELECT status FROM initiatives WHERE id = ?`, oldID).Scan(&status); err != nil {
		t.Fatalf("read old status: %v", err)
	}
	if status != string(domain.InitiativeExpired) {
		t.Fatalf("old status = %q, want expired", status)
	}
}

func TestDiaryRepoUpsertAndRange(t *testing.T) {
	store := newTestStore(t)
	repo := NewDiaryRepo(store)
	ctx := context.Background()

	day := time.Date(2026, 3, 10, 0, 0, 0, 0, testLoc)
	next := day.AddDate(0, 0, 1)

	entry := domain.DiaryEntry{
		Day: day, Summary: "first", Highlights: []string{"a"}, SourceIDs: []int64{1, 2},
	}
	if err := repo.Upsert(ctx, entry); err != nil {
		t.Fatalf("upsert: %v", err)
	}

	got, err := repo.Get(ctx, day, testLoc)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.Summary != "first" || len(got.Highlights) != 1 || len(got.SourceIDs) != 2 {
		t.Fatalf("unexpected entry: %+v", got)
	}

	entry.Summary = "replaced"
	entry.Highlights = []string{"b", "c"}
	if err := repo.Upsert(ctx, entry); err != nil {
		t.Fatalf("second upsert: %v", err)
	}
	got, err = repo.Get(ctx, day, testLoc)
	if err != nil {
		t.Fatalf("get after upsert: %v", err)
	}
	if got.Summary != "replaced" || len(got.Highlights) != 2 {
		t.Fatalf("upsert did not replace: %+v", got)
	}

	if err := repo.Upsert(ctx, domain.DiaryEntry{Day: next, Summary: "tomorrow"}); err != nil {
		t.Fatalf("upsert next: %v", err)
	}
	rangeEntries, err := repo.ListRange(ctx, day, next.AddDate(0, 0, 1), testLoc)
	if err != nil {
		t.Fatalf("list range: %v", err)
	}
	if len(rangeEntries) != 2 {
		t.Fatalf("got %d entries, want 2", len(rangeEntries))
	}

	if _, err := repo.Get(ctx, day.AddDate(0, 0, 5), testLoc); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("get missing: err = %v, want ErrNotFound", err)
	}
}

func TestTickRepoClaimLifecycle(t *testing.T) {
	store := newTestStore(t)
	repo := NewTickRepo(store)
	ctx := context.Background()

	window := time.Date(2026, 3, 10, 9, 0, 0, 0, testLoc)

	claimed, err := repo.Claim(ctx, domain.TickHourly, window)
	if err != nil {
		t.Fatalf("first claim: %v", err)
	}
	if !claimed {
		t.Fatal("first claim = false, want true")
	}

	claimed, err = repo.Claim(ctx, domain.TickHourly, window)
	if err != nil {
		t.Fatalf("second claim: %v", err)
	}
	if claimed {
		t.Fatal("second claim = true, want false")
	}

	if err := repo.MarkFailed(ctx, domain.TickHourly, window, "boom"); err != nil {
		t.Fatalf("mark failed: %v", err)
	}
	claimed, err = repo.Claim(ctx, domain.TickHourly, window)
	if err != nil {
		t.Fatalf("claim after failure: %v", err)
	}
	if !claimed {
		t.Fatal("claim after failure = false, want true")
	}

	if err := repo.MarkDone(ctx, domain.TickHourly, window); err != nil {
		t.Fatalf("mark done: %v", err)
	}
	claimed, err = repo.Claim(ctx, domain.TickHourly, window)
	if err != nil {
		t.Fatalf("claim after done: %v", err)
	}
	if claimed {
		t.Fatal("claim after done = true, want false")
	}

	other, err := repo.Claim(ctx, domain.TickDaily, window)
	if err != nil {
		t.Fatalf("claim other kind: %v", err)
	}
	if !other {
		t.Fatal("claim other kind = false, want true")
	}
}

func TestProfileRepoLatestAndList(t *testing.T) {
	store := newTestStore(t)
	repo := NewProfileRepo(store)
	ctx := context.Background()

	if _, err := repo.Latest(ctx); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("latest on empty: err = %v, want ErrNotFound", err)
	}

	first, err := repo.Save(ctx, "hash-1", "v1")
	if err != nil {
		t.Fatalf("save first: %v", err)
	}
	second, err := repo.Save(ctx, "hash-2", "v2")
	if err != nil {
		t.Fatalf("save second: %v", err)
	}

	latest, err := repo.Latest(ctx)
	if err != nil {
		t.Fatalf("latest: %v", err)
	}
	if latest.ID != second || latest.Content != "v2" {
		t.Fatalf("latest = %+v, want id %d", latest, second)
	}

	versions, err := repo.List(ctx, 1)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(versions) != 1 || versions[0].ID != second {
		t.Fatalf("list = %+v, want newest only", versions)
	}

	versions, err = repo.List(ctx, 10)
	if err != nil {
		t.Fatalf("list all: %v", err)
	}
	if len(versions) != 2 || versions[0].ID != second || versions[1].ID != first {
		t.Fatalf("list all = %+v, want newest first", versions)
	}
}
