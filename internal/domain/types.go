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

// TimelinePoint is one milestone of the day with its local hour. It exists so
// a question like "what did I do at 15:00" is answered from the diary instead
// of re-reading raw messages.
type TimelinePoint struct {
	At   string // local HH:MM
	Text string
}

// DiaryEntry is the consolidated record of one local day. It is derived
// state: safe to delete and regenerate from messages.
type DiaryEntry struct {
	Day        time.Time // local midnight of the day described
	Summary    string
	Highlights []string
	Timeline   []TimelinePoint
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

// RoutineStatus is the lifecycle of a scheduled routine.
type RoutineStatus string

const (
	RoutineActive RoutineStatus = "active"
	RoutinePaused RoutineStatus = "paused"
)

// Routine is a user-requested recurring activation. Unlike the proactive tick,
// the model does not decide whether it fires: the cron expression does.
type Routine struct {
	ID        int64
	Name      string
	CronExpr  string
	Prompt    string
	Status    RoutineStatus
	CreatedAt time.Time
	// EndsAt is the last instant the routine may fire (inclusive). Nil means
	// no end: the cron repeats forever. A one-off reminder sets EndsAt to the
	// only window it is allowed to run.
	EndsAt    *time.Time
	LastRunAt *time.Time
	LastError string
}

// RoutineRunStatus is the state of one routine window execution.
type RoutineRunStatus string

const (
	RoutineRunRunning RoutineRunStatus = "running"
	RoutineRunDone    RoutineRunStatus = "done"
	RoutineRunFailed  RoutineRunStatus = "failed"
)

// RoutineRun records one claimed window for a routine. The (RoutineID,
// WindowStart) pair makes execution idempotent, even across restarts.
type RoutineRun struct {
	RoutineID   int64
	WindowStart time.Time
	Status      RoutineRunStatus
	StartedAt   time.Time
	FinishedAt  *time.Time
	Error       string
	MessageID   *int64
}
