package domain

import (
	"context"
	"time"
)

// MessageRepository is the append-only conversation log.
// Day-scoped queries resolve the local day through the given location.
type MessageRepository interface {
	Append(ctx context.Context, m Message) (int64, error)
	ListByDay(ctx context.Context, day time.Time, loc *time.Location) ([]Message, error)
	ListSince(ctx context.Context, since time.Time) ([]Message, error)
	// LastUserMessage returns the newest user turn. The second result is false
	// when the user never wrote, which is different from "cannot read".
	LastUserMessage(ctx context.Context) (Message, bool, error)
}

// TaskRepository is the task store. Deadline is optional throughout.
type TaskRepository interface {
	Create(ctx context.Context, name string, deadline *time.Time, description string) (int64, error)
	GetByID(ctx context.Context, id int64) (Task, error)
	ListAll(ctx context.Context) ([]Task, error)
	ListRange(ctx context.Context, from, to time.Time) ([]Task, error)
	ListOverdue(ctx context.Context, now time.Time) ([]Task, error)
	UpdateStatus(ctx context.Context, id int64, status TaskStatus) error
	Delete(ctx context.Context, id int64) error
}

// InitiativeRepository stores proactive messages and drives the daily quota.
type InitiativeRepository interface {
	Create(ctx context.Context, in Initiative) (int64, error)
	ListByDay(ctx context.Context, day time.Time, loc *time.Location) ([]Initiative, error)
	CountByDay(ctx context.Context, day time.Time, loc *time.Location) (int, error)
	MarkAnswered(ctx context.Context, id int64, at time.Time) error
	ExpireOlderThan(ctx context.Context, cutoff time.Time) (int64, error)
	// Last returns the newest initiatives, most recent first. It feeds the
	// spacing signal: a long unanswered streak means the user is absent.
	Last(ctx context.Context, limit int) ([]Initiative, error)
}

// DiaryRepository stores one consolidated entry per local day.
type DiaryRepository interface {
	Upsert(ctx context.Context, e DiaryEntry) error
	Get(ctx context.Context, day time.Time, loc *time.Location) (DiaryEntry, error)
	ListRange(ctx context.Context, from, to time.Time, loc *time.Location) ([]DiaryEntry, error)
}

// TickRepository claims tick windows so each one runs at most once.
type TickRepository interface {
	Claim(ctx context.Context, kind TickKind, windowStart time.Time) (bool, error)
	MarkDone(ctx context.Context, kind TickKind, windowStart time.Time) error
	MarkFailed(ctx context.Context, kind TickKind, windowStart time.Time, cause string) error
}

// RoutineRepository is the fifth write path: user-requested recurring
// activations. It also owns the run ledger that makes each window idempotent.
type RoutineRepository interface {
	Insert(ctx context.Context, r Routine) (int64, error)
	ListActive(ctx context.Context) ([]Routine, error)
	List(ctx context.Context) ([]Routine, error)
	Delete(ctx context.Context, id int64) error
	// CountLive reports how many routines can still fire at now: active and
	// not past their ends_at. Expired one-shots stay in the table as history
	// but must not consume the user's routine limit.
	CountLive(ctx context.Context, now time.Time) (int, error)

	// Claim reserves one window for a routine. It returns true when this
	// caller must run it: a new window, or a retry after a failed attempt.
	Claim(ctx context.Context, routineID int64, windowStart time.Time) (bool, error)
	MarkDone(ctx context.Context, routineID int64, windowStart time.Time, messageID int64) error
	MarkFailed(ctx context.Context, routineID int64, windowStart time.Time, cause string) error
	// LastWindow returns the newest claimed window, or nil when none ran.
	LastWindow(ctx context.Context, routineID int64) (*time.Time, error)
}

// ProfileRepository stores versioned USER.md snapshots.
type ProfileRepository interface {
	Save(ctx context.Context, contentHash, content string) (int64, error)
	Latest(ctx context.Context) (ProfileVersion, error)
	List(ctx context.Context, limit int) ([]ProfileVersion, error)
	Count(ctx context.Context) (int, error)
}
