// Package domain holds the entities and ports of the AI Self harness.
// It has no knowledge of storage, providers or channels.
package domain

import "time"

// MessageRole identifies who produced a conversation message.
type MessageRole string

const (
	RoleUser  MessageRole = "user"
	RoleAgent MessageRole = "agent"
)

// Mode identifies what triggered an activation.
type Mode string

const (
	ModeReactive  Mode = "reactive"
	ModeProactive Mode = "proactive"
)

// Message is one immutable turn of conversation. The log is append-only:
// it is never updated, only read to rebuild context or the diary.
type Message struct {
	ID      int64
	At      time.Time
	Role    MessageRole
	Content string
	Mode    Mode
}

// TaskStatus is the lifecycle of a task.
type TaskStatus string

const (
	TaskPending    TaskStatus = "PENDING"
	TaskInProgress TaskStatus = "IN_PROGRESS"
	TaskDone       TaskStatus = "DONE"
	TaskCancelled  TaskStatus = "CANCELLED"
)

// Task is a unit of work. Deadline is optional: "call the dentist" has no date.
type Task struct {
	ID          int64
	Name        string
	Deadline    *time.Time
	Status      TaskStatus
	Description string
}

// InitiativeStatus tracks a proactive message until it resolves.
type InitiativeStatus string

const (
	InitiativePending  InitiativeStatus = "pending"
	InitiativeAnswered InitiativeStatus = "answered"
	InitiativeExpired  InitiativeStatus = "expired"
)

// Initiative is a proactive message the agent decided to send. It is the
// only record of proactive speech, and it feeds the daily quota.
type Initiative struct {
	ID         int64
	SentAt     time.Time
	Topic      string
	Message    string
	Status     InitiativeStatus
	AnsweredAt *time.Time
}

// DiaryEntry is the consolidated record of one local day. It is derived
// state: safe to delete and regenerate from messages.
type DiaryEntry struct {
	Day        time.Time // local midnight of the day described
	Summary    string
	Highlights []string
	SourceIDs  []int64
	CreatedAt  time.Time
}

// ProfileVersion is an immutable snapshot of USER.md.
type ProfileVersion struct {
	ID          int64
	ContentHash string
	Content     string
	CreatedAt   time.Time
}

// TickKind identifies a scheduled harness tick.
type TickKind string

const (
	TickHourly TickKind = "hourly"
	TickDaily  TickKind = "daily"
	TickWeekly TickKind = "weekly"
)

// TickStatus is the state of one tick window.
type TickStatus string

const (
	TickRunning TickStatus = "running"
	TickDone    TickStatus = "done"
	TickFailed  TickStatus = "failed"
)

// TickRun records one window execution. It makes ticks idempotent and
// allows catch-up after downtime.
type TickRun struct {
	Kind        TickKind
	WindowStart time.Time
	Status      TickStatus
	StartedAt   time.Time
	FinishedAt  *time.Time
	Error       string
}
