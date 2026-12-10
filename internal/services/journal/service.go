// Package journal derives durable summaries from the message log: the daily
// entry and the weekly reconciliation. Both are regenerable from primary data.
package journal

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"
	"unicode/utf8"

	charm "github.com/charmbracelet/log"

	"github.com/carlospereira5/PersonalAssistant/agent/assembly"
	"github.com/carlospereira5/PersonalAssistant/agent/llm"
	"github.com/carlospereira5/PersonalAssistant/internal/domain"
	"github.com/carlospereira5/PersonalAssistant/internal/files"
	"github.com/carlospereira5/PersonalAssistant/internal/services/jsonout"
)

// Reason explains what a run did.
type Reason string

const (
	ReasonJournaled  Reason = "journaled"
	ReasonReconciled Reason = "reconciled"
	ReasonAlreadyRan Reason = "already_ran"
	ReasonEmptyDay   Reason = "empty_day"
)

// noActivity is recorded verbatim for days without messages. It is a fact,
// not invented content.
const noActivity = "Sin actividad registrada."

const (
	// maxTokensDaily: resumen y viñetas del día.
	maxTokensDaily = 1000
	// maxTokensWeekly: informe más el JSON de cambios propuestos.
	maxTokensWeekly = 1600
)

// abandonedAfter is how long a task may stay overdue before the weekly
// reconciliation flags it as abandoned.
const abandonedAfter = 7 * 24 * time.Hour

// PromptBuilder assembles the system prompt for one activation.
type PromptBuilder interface {
	Build(ctx context.Context, mode assembly.Mode, now time.Time) (string, error)
}

// DailyResult is the outcome of one daily close.
type DailyResult struct {
	Reason   Reason
	Messages int
}

// DailyConfig wires the daily close.
type DailyConfig struct {
	Prompts     PromptBuilder
	Completion  llm.Completion
	Messages    domain.MessageRepository
	Diary       domain.DiaryRepository
	Ticks       domain.TickRepository
	Location    *time.Location
	Now         func() time.Time
	Temperature float64
	Logger      *charm.Logger
}

// Daily writes one diary entry per local day.
type Daily struct {
	prompts     PromptBuilder
	completion  llm.Completion
	messages    domain.MessageRepository
	diary       domain.DiaryRepository
	ticks       domain.TickRepository
	loc         *time.Location
	now         func() time.Time
	temperature float64
	logger      *charm.Logger
}

// NewDaily validates the wiring.
func NewDaily(cfg DailyConfig) (*Daily, error) {
	switch {
	case cfg.Prompts == nil:
		return nil, fmt.Errorf("journal: Prompts is required")
	case cfg.Completion == nil:
		return nil, fmt.Errorf("journal: Completion is required")
	case cfg.Messages == nil:
		return nil, fmt.Errorf("journal: Messages is required")
	case cfg.Diary == nil:
		return nil, fmt.Errorf("journal: Diary is required")
	case cfg.Ticks == nil:
		return nil, fmt.Errorf("journal: Ticks is required")
	case cfg.Location == nil:
		return nil, fmt.Errorf("journal: Location is required")
	}

	now := cfg.Now
	if now == nil {
		now = time.Now
	}
	logger := cfg.Logger
	if logger == nil {
		logger = charm.Default()
	}
	temperature := cfg.Temperature
	if temperature == 0 {
		temperature = 0.2
	}

	return &Daily{
		prompts:     cfg.Prompts,
		completion:  cfg.Completion,
		messages:    cfg.Messages,
		diary:       cfg.Diary,
		ticks:       cfg.Ticks,
		loc:         cfg.Location,
		now:         now,
		temperature: temperature,
		logger:      logger.WithPrefix("Daily"),
	}, nil
}

// Run closes one local day. It is idempotent per day: the window is the local
// midnight, so a restart cannot produce two entries.
func (d *Daily) Run(ctx context.Context, day time.Time) (DailyResult, error) {
	start := localDay(day, d.loc)

	claimed, err := d.ticks.Claim(ctx, domain.TickDaily, start)
	if err != nil {
		return DailyResult{}, fmt.Errorf("journal: claim: %w", err)
	}
	if !claimed {
		return DailyResult{Reason: ReasonAlreadyRan}, nil
	}

	result, err := d.generate(ctx, start)
	if err != nil {
		if markErr := d.ticks.MarkFailed(ctx, domain.TickDaily, start, err.Error()); markErr != nil {
			d.logger.Error("Could not mark daily tick failed", "error", markErr)
		}
		return result, err
	}
	if err := d.ticks.MarkDone(ctx, domain.TickDaily, start); err != nil {
		return result, fmt.Errorf("journal: mark done: %w", err)
	}
	return result, nil
}

// Regenerate rebuilds an entry from the stored messages, ignoring the claim.
// This is the repair path promised by the spec: delete the entry, rebuild it.
func (d *Daily) Regenerate(ctx context.Context, day time.Time) (DailyResult, error) {
	return d.generate(ctx, localDay(day, d.loc))
}

type journalOut struct {
	Summary    string   `json:"summary"`
	Highlights []string `json:"highlights"`
}

func (d *Daily) generate(ctx context.Context, start time.Time) (DailyResult, error) {
	msgs, err := d.messages.ListByDay(ctx, start, d.loc)
	if err != nil {
		return DailyResult{}, fmt.Errorf("journal: load messages: %w", err)
	}

	if len(msgs) == 0 {
		// No messages, no inference: an empty day is recorded as empty.
		if err := d.diary.Upsert(ctx, domain.DiaryEntry{
			Day: start, Summary: noActivity, CreatedAt: d.now(),
		}); err != nil {
			return DailyResult{}, fmt.Errorf("journal: upsert empty day: %w", err)
		}
		return DailyResult{Reason: ReasonEmptyDay}, nil
	}

	endOfDay := start.AddDate(0, 0, 1).Add(-time.Minute)
	system, err := d.prompts.Build(ctx, assembly.ModeJournal, endOfDay)
	if err != nil {
		return DailyResult{}, fmt.Errorf("journal: assemble: %w", err)
	}

	resp, err := d.completion.Complete(ctx, llm.CompletionRequest{
		System:      system,
		Messages:    []llm.Message{{Role: llm.RoleUser, Content: "Cierre del día."}},
		Temperature: float32(d.temperature),
		MaxTokens:   maxTokensDaily,
	})
	if err != nil {
		return DailyResult{}, fmt.Errorf("journal: completion: %w", err)
	}

	out, _ := jsonout.Decode[journalOut](resp.Text)
	summary := strings.TrimSpace(out.Summary)
	if summary == "" {
		summary = strings.TrimSpace(resp.Text)
	}
	if summary == "" {
		summary = noActivity
	}

	highlights := cleanHighlights(out.Highlights)
	if len(highlights) == 0 && summary != noActivity {
		// The spec requires at least one highlight when there was activity.
		// Deriving it from the summary keeps it grounded.
		highlights = []string{firstLine(summary)}
	}

	entry := domain.DiaryEntry{
		Day:        start,
		Summary:    summary,
		Highlights: highlights,
		SourceIDs:  messageIDs(msgs),
		CreatedAt:  d.now(),
	}
	if err := d.diary.Upsert(ctx, entry); err != nil {
		return DailyResult{}, fmt.Errorf("journal: upsert: %w", err)
	}

	d.logger.Info("Day closed", "day", start.Format("2006-01-02"), "messages", len(msgs))
	return DailyResult{Reason: ReasonJournaled, Messages: len(msgs)}, nil
}

func localDay(day time.Time, loc *time.Location) time.Time {
	in := day.In(loc)
	return time.Date(in.Year(), in.Month(), in.Day(), 0, 0, 0, 0, loc)
}

// weekStart returns the local Monday midnight of the week containing week.
func weekStart(week time.Time, loc *time.Location) time.Time {
	day := localDay(week, loc)
	offset := (int(day.Weekday()) + 6) % 7 // Monday is 0
	return day.AddDate(0, 0, -offset)
}

func messageIDs(msgs []domain.Message) []int64 {
	ids := make([]int64, 0, len(msgs))
	for _, m := range msgs {
		ids = append(ids, m.ID)
	}
	return ids
}

func cleanHighlights(raw []string) []string {
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		if item = strings.TrimSpace(item); item != "" {
			out = append(out, item)
		}
	}
	return out
}

func firstLine(text string) string {
	line := strings.TrimSpace(strings.SplitN(text, "\n", 2)[0])
	const limit = 120
	if utf8.RuneCountInString(line) <= limit {
		return line
	}
	return string([]rune(line)[:limit])
}

// --- weekly reconciliation -------------------------------------------------

// WeeklyResult is the outcome of one reconciliation.
type WeeklyResult struct {
	Reason         Reason
	Report         string
	Abandoned      []domain.Task
	ProfileUpdated bool
}

// WeeklyConfig wires the weekly reconciliation.
type WeeklyConfig struct {
	Prompts     PromptBuilder
	Completion  llm.Completion
	Diary       domain.DiaryRepository
	Tasks       domain.TaskRepository
	Profiles    domain.ProfileRepository
	Ticks       domain.TickRepository
	Outbound    Outbound
	ProfilePath string
	Location    *time.Location
	Now         func() time.Time
	Temperature float64
	Logger      *charm.Logger
}

// Outbound delivers a message to the user.
type Outbound func(ctx context.Context, text string) error

// Weekly closes a week: report for the user plus a versioned profile update.
type Weekly struct {
	prompts     PromptBuilder
	completion  llm.Completion
	diary       domain.DiaryRepository
	tasks       domain.TaskRepository
	profiles    domain.ProfileRepository
	ticks       domain.TickRepository
	outbound    Outbound
	profilePath string
	loc         *time.Location
	now         func() time.Time
	temperature float64
	logger      *charm.Logger
}

// NewWeekly validates the wiring.
func NewWeekly(cfg WeeklyConfig) (*Weekly, error) {
	switch {
	case cfg.Prompts == nil:
		return nil, fmt.Errorf("journal: Prompts is required")
	case cfg.Completion == nil:
		return nil, fmt.Errorf("journal: Completion is required")
	case cfg.Diary == nil:
		return nil, fmt.Errorf("journal: Diary is required")
	case cfg.Tasks == nil:
		return nil, fmt.Errorf("journal: Tasks is required")
	case cfg.Profiles == nil:
		return nil, fmt.Errorf("journal: Profiles is required")
	case cfg.Ticks == nil:
		return nil, fmt.Errorf("journal: Ticks is required")
	case cfg.Outbound == nil:
		return nil, fmt.Errorf("journal: Outbound is required")
	case cfg.ProfilePath == "":
		return nil, fmt.Errorf("journal: ProfilePath is required")
	case cfg.Location == nil:
		return nil, fmt.Errorf("journal: Location is required")
	}

	now := cfg.Now
	if now == nil {
		now = time.Now
	}
	logger := cfg.Logger
	if logger == nil {
		logger = charm.Default()
	}
	temperature := cfg.Temperature
	if temperature == 0 {
		temperature = 0.2
	}

	return &Weekly{
		prompts:     cfg.Prompts,
		completion:  cfg.Completion,
		diary:       cfg.Diary,
		tasks:       cfg.Tasks,
		profiles:    cfg.Profiles,
		ticks:       cfg.Ticks,
		outbound:    cfg.Outbound,
		profilePath: cfg.ProfilePath,
		loc:         cfg.Location,
		now:         now,
		temperature: temperature,
		logger:      logger.WithPrefix("Weekly"),
	}, nil
}

// Run reconciles the week containing week. It is idempotent per week: the
// window is the local Monday midnight.
func (w *Weekly) Run(ctx context.Context, week time.Time) (WeeklyResult, error) {
	start := weekStart(week, w.loc)

	claimed, err := w.ticks.Claim(ctx, domain.TickWeekly, start)
	if err != nil {
		return WeeklyResult{}, fmt.Errorf("journal: claim weekly: %w", err)
	}
	if !claimed {
		return WeeklyResult{Reason: ReasonAlreadyRan}, nil
	}

	result, err := w.reconcile(ctx, start)
	if err != nil {
		if markErr := w.ticks.MarkFailed(ctx, domain.TickWeekly, start, err.Error()); markErr != nil {
			w.logger.Error("Could not mark weekly tick failed", "error", markErr)
		}
		return result, err
	}
	if err := w.ticks.MarkDone(ctx, domain.TickWeekly, start); err != nil {
		return result, fmt.Errorf("journal: mark weekly done: %w", err)
	}
	return result, nil
}

type profileChange struct {
	Change   string `json:"change"`
	Evidence string `json:"evidence"`
}

type weeklyOut struct {
	Report         string          `json:"report"`
	ProfileChanges []profileChange `json:"profile_changes"`
	UserMD         string          `json:"user_md"`
}

func (w *Weekly) reconcile(ctx context.Context, start time.Time) (WeeklyResult, error) {
	end := start.AddDate(0, 0, 7)

	entries, err := w.diary.ListRange(ctx, start, end, w.loc)
	if err != nil {
		return WeeklyResult{}, fmt.Errorf("journal: load diary: %w", err)
	}

	all, err := w.tasks.ListAll(ctx)
	if err != nil {
		return WeeklyResult{}, fmt.Errorf("journal: load tasks: %w", err)
	}
	abandoned := abandonedTasks(all, w.now())

	current, err := w.currentProfile()
	if err != nil {
		return WeeklyResult{}, err
	}

	system, err := w.prompts.Build(ctx, assembly.ModeWeekly, end.Add(-time.Minute))
	if err != nil {
		return WeeklyResult{}, fmt.Errorf("journal: assemble weekly: %w", err)
	}

	resp, err := w.completion.Complete(ctx, llm.CompletionRequest{
		System:      system,
		Messages:    []llm.Message{{Role: llm.RoleUser, Content: "Cierre semanal."}},
		Temperature: float32(w.temperature),
		MaxTokens:   maxTokensWeekly,
	})
	if err != nil {
		return WeeklyResult{}, fmt.Errorf("journal: completion weekly: %w", err)
	}

	out, _ := jsonout.Decode[weeklyOut](resp.Text)
	report := strings.TrimSpace(out.Report)
	if report == "" {
		report = strings.TrimSpace(resp.Text)
	}

	if report != "" {
		if err := w.outbound(ctx, report); err != nil {
			return WeeklyResult{}, fmt.Errorf("journal: deliver report: %w", err)
		}
	}

	updated := false
	if w.canApplyProfile(out, current) {
		if err := w.applyProfile(out.UserMD, current); err != nil {
			return WeeklyResult{Report: report, Abandoned: abandoned}, err
		}
		updated = true
	}

	w.logger.Info("Week reconciled",
		"week", start.Format("2006-01-02"),
		"entries", len(entries),
		"abandoned", len(abandoned),
		"profile_updated", updated)

	return WeeklyResult{
		Reason:         ReasonReconciled,
		Report:         report,
		Abandoned:      abandoned,
		ProfileUpdated: updated,
	}, nil
}

// canApplyProfile is the guard against profile changes with no evidence.
// A change proposed without diary evidence is discarded, not applied.
func (w *Weekly) canApplyProfile(out weeklyOut, current string) bool {
	candidate := strings.TrimSpace(out.UserMD)
	if candidate == "" || candidate == strings.TrimSpace(current) {
		return false
	}
	if len(out.ProfileChanges) == 0 {
		return false
	}
	for _, change := range out.ProfileChanges {
		if strings.TrimSpace(change.Evidence) == "" {
			w.logger.Warn("Discarding profile update without evidence", "change", change.Change)
			return false
		}
	}
	return true
}

// applyProfile versions the content it is about to replace, then writes the
// new profile atomically. The file stays the source of truth (D5); the
// versions table only keeps replaced states, so the latest row is always the
// state to roll back to.
func (w *Weekly) applyProfile(next, current string) error {
	if _, err := w.profiles.Save(context.Background(), files.Hash(current), current); err != nil {
		return fmt.Errorf("journal: save profile version: %w", err)
	}
	if err := files.SaveAtomic(w.profilePath, next); err != nil {
		return fmt.Errorf("journal: write profile: %w", err)
	}
	return nil
}

// Rollback restores the profile to the version saved before the last update.
// The replaced content is stored as a new version, so a rollback can be undone.
func (w *Weekly) Rollback(ctx context.Context) (string, error) {
	latest, err := w.profiles.Latest(ctx)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return "", fmt.Errorf("journal: no profile version to roll back to")
		}
		return "", fmt.Errorf("journal: load latest profile version: %w", err)
	}

	current, err := w.currentProfile()
	if err != nil {
		return "", err
	}

	if err := files.SaveAtomic(w.profilePath, latest.Content); err != nil {
		return "", fmt.Errorf("journal: restore profile: %w", err)
	}
	if current != "" && files.Hash(current) != latest.ContentHash {
		if _, err := w.profiles.Save(ctx, files.Hash(current), current); err != nil {
			w.logger.Error("Could not keep the replaced profile as a version", "error", err)
		}
	}

	w.logger.Info("Profile rolled back", "version", latest.ID)
	return latest.Content, nil
}

// currentProfile reads USER.md, treating a missing file as an empty profile.
func (w *Weekly) currentProfile() (string, error) {
	exists, err := files.Exists(w.profilePath)
	if err != nil {
		return "", err
	}
	if !exists {
		return "", nil
	}
	content, err := files.Load(w.profilePath)
	if err != nil {
		if os.IsNotExist(err) {
			return "", nil
		}
		return "", fmt.Errorf("journal: read profile: %w", err)
	}
	return content, nil
}

func abandonedTasks(tasks []domain.Task, now time.Time) []domain.Task {
	cutoff := now.Add(-abandonedAfter)
	out := make([]domain.Task, 0)
	for _, task := range tasks {
		if task.Deadline == nil {
			continue
		}
		open := task.Status == domain.TaskPending || task.Status == domain.TaskInProgress
		if open && task.Deadline.Before(cutoff) {
			out = append(out, task)
		}
	}
	return out
}
