// Package routines runs user-requested recurring activations ("routines").
//
// Unlike the proactive tick, the model does not decide whether a routine
// fires: a cron expression does. The rail is deterministic; producing the
// content (with one web search) is the model's job. Routines are the fifth
// write path: they are created by the user, never by a tick.
package routines

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	charm "github.com/charmbracelet/log"
	"github.com/robfig/cron/v3"

	"github.com/carlospereira5/PersonalAssistant/agent/assembly"
	"github.com/carlospereira5/PersonalAssistant/agent/llm"
	"github.com/carlospereira5/PersonalAssistant/internal/domain"
)

const (
	// maxTokensRoutine: una rutina es un mensaje breve, pero los modelos con
	// razonamiento gastan tokens ocultos antes de emitir texto. Igual que el
	// tick proactivo, el tope es explícito para acotar el costo.
	maxTokensRoutine = 1000

	// minInterval es el rail: una rutina no puede dispararse más de una vez
	// por hora. Se valida al crear, recorriendo las próximas activaciones.
	minInterval = time.Hour

	// validationHorizon acota el recorrido de validación a algo más de un año,
	// suficiente para cubrir patrones diarios, semanales y mensuales.
	validationHorizon = 400 * 24 * time.Hour

	// maxValidationSteps y maxCatchUpSteps acotan los bucles de parseo.
	maxValidationSteps = 5000
	maxCatchUpSteps    = 1000

	// catchUpLookback limita la recuperación de arranque: un mensaje de hace
	// dos días no sirve, así que solo se recupera la última ventana reciente.
	catchUpLookback = 24 * time.Hour
)

// PromptBuilder assembles the routine prompt (ModeRoutine).
type PromptBuilder interface {
	BuildRoutine(ctx context.Context, now time.Time, brief assembly.RoutineBrief) (string, error)
}

// Outbound delivers a message to the user.
type Outbound func(ctx context.Context, text string) error

// Config wires the routine tick.
type Config struct {
	Prompts     PromptBuilder
	Completion  llm.Completion
	Routines    domain.RoutineRepository
	Messages    domain.MessageRepository
	Outbound    Outbound
	Location    *time.Location
	Now         func() time.Time
	Temperature float64
	Logger      *charm.Logger
}

// Service evaluates routines once per minute.
type Service struct {
	prompts     PromptBuilder
	completion  llm.Completion
	routines    domain.RoutineRepository
	messages    domain.MessageRepository
	outbound    Outbound
	loc         *time.Location
	now         func() time.Time
	temperature float64
	logger      *charm.Logger
}

// New validates the wiring.
func New(cfg Config) (*Service, error) {
	switch {
	case cfg.Prompts == nil:
		return nil, fmt.Errorf("routines: Prompts is required")
	case cfg.Completion == nil:
		return nil, fmt.Errorf("routines: Completion is required")
	case cfg.Routines == nil:
		return nil, fmt.Errorf("routines: Routines is required")
	case cfg.Messages == nil:
		return nil, fmt.Errorf("routines: Messages is required")
	case cfg.Outbound == nil:
		return nil, fmt.Errorf("routines: Outbound is required")
	case cfg.Location == nil:
		return nil, fmt.Errorf("routines: Location is required")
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
		temperature = 0.5
	}

	return &Service{
		prompts:     cfg.Prompts,
		completion:  cfg.Completion,
		routines:    cfg.Routines,
		messages:    cfg.Messages,
		outbound:    cfg.Outbound,
		loc:         cfg.Location,
		now:         now,
		temperature: temperature,
		logger:      logger.WithPrefix("Routines"),
	}, nil
}

// TickResult summarizes one Run or CatchUp.
type TickResult struct {
	Evaluated int
	Due       int
	Sent      int
}

// Run executes every active routine whose cron matches the current minute.
// One failing routine never blocks the others.
func (s *Service) Run(ctx context.Context, at time.Time) (TickResult, error) {
	at = at.In(s.loc)
	minute := at.Truncate(time.Minute)

	active, err := s.routines.ListActive(ctx)
	if err != nil {
		return TickResult{}, fmt.Errorf("routines: list active: %w", err)
	}

	var result TickResult
	var errs []error
	for _, rt := range active {
		// A routine with an end fires on schedule until its last allowed
		// instant and is skipped forever after. It stays in the table so the
		// user can still see it, but it is never evaluated again.
		if expired(rt, minute) {
			continue
		}
		result.Evaluated++

		sched, err := parseSchedule(rt.CronExpr, s.loc)
		if err != nil {
			s.logger.Error("Routine has an invalid cron expression", "routine", rt.ID, "error", err)
			continue
		}
		if !isDue(sched, minute) {
			continue
		}

		result.Due++
		sent, err := s.execute(ctx, rt, minute)
		if err != nil {
			errs = append(errs, fmt.Errorf("routine %d: %w", rt.ID, err))
			continue
		}
		if sent {
			result.Sent++
		}
	}
	return result, errors.Join(errs...)
}

// CatchUp recovers the last missed window per routine at startup. It runs at
// most once per routine, never once per missed minute, and never recovers a
// window older than catchUpLookback.
func (s *Service) CatchUp(ctx context.Context, now time.Time) (TickResult, error) {
	now = now.In(s.loc)

	active, err := s.routines.ListActive(ctx)
	if err != nil {
		return TickResult{}, fmt.Errorf("routines: list active: %w", err)
	}

	var result TickResult
	var errs []error
	for _, rt := range active {
		result.Evaluated++

		sched, err := parseSchedule(rt.CronExpr, s.loc)
		if err != nil {
			s.logger.Error("Routine has an invalid cron expression", "routine", rt.ID, "error", err)
			continue
		}
		last, err := s.routines.LastWindow(ctx, rt.ID)
		if err != nil {
			errs = append(errs, fmt.Errorf("routine %d: last window: %w", rt.ID, err))
			continue
		}
		window, ok := latestMissed(sched, now, last, rt.CreatedAt)
		if !ok || expired(rt, window) {
			continue
		}

		result.Due++
		sent, err := s.execute(ctx, rt, window)
		if err != nil {
			errs = append(errs, fmt.Errorf("routine %d: %w", rt.ID, err))
			continue
		}
		if sent {
			result.Sent++
		}
	}
	return result, errors.Join(errs...)
}

// execute claims one window and runs it. It returns whether a message was
// delivered. A claimed window is never run twice.
func (s *Service) execute(ctx context.Context, rt domain.Routine, window time.Time) (bool, error) {
	claimed, err := s.routines.Claim(ctx, rt.ID, window)
	if err != nil {
		return false, fmt.Errorf("claim: %w", err)
	}
	if !claimed {
		return false, nil
	}

	system, err := s.prompts.BuildRoutine(ctx, window, assembly.RoutineBrief{
		Name: rt.Name, Prompt: rt.Prompt,
	})
	if err != nil {
		s.fail(ctx, rt.ID, window, err)
		return false, fmt.Errorf("assemble: %w", err)
	}

	resp, err := s.completion.Complete(ctx, llm.CompletionRequest{
		System: system,
		// El contexto completo va en el system prompt. Este turno fijo mantiene
		// el request bien formado y el prefijo cacheable.
		Messages:    []llm.Message{{Role: llm.RoleUser, Content: "Ejecución de rutina."}},
		Tools:       []llm.ToolDef{{ServerTool: llm.ServerToolWebSearch}},
		Temperature: float32(s.temperature),
		MaxTokens:   maxTokensRoutine,
	})
	if err != nil {
		s.fail(ctx, rt.ID, window, err)
		return false, fmt.Errorf("completion: %w", err)
	}

	s.logger.Debug("Routine evaluated",
		"routine", rt.ID,
		"prompt_tokens", resp.Usage.PromptTokens,
		"completion_tokens", resp.Usage.CompletionTokens)

	// A truncated reply is half-written: never deliver it. Close the window so
	// the same broken output is not retried on the next claim.
	if resp.FinishReason == "length" {
		s.logger.Warn("Routine reply truncated, not sending", "routine", rt.ID)
		s.done(ctx, rt.ID, window, 0)
		return false, nil
	}

	text := strings.TrimSpace(resp.Text)
	if text == "" {
		s.done(ctx, rt.ID, window, 0)
		return false, nil
	}

	if err := s.outbound(ctx, text); err != nil {
		// Do not retry: a second send of the same message is worse than a lost
		// one. Close the window and log.
		s.done(ctx, rt.ID, window, 0)
		return false, fmt.Errorf("deliver: %w", err)
	}

	var messageID int64
	if id, err := s.messages.Append(ctx, domain.Message{
		At: s.now(), Role: domain.RoleAgent, Content: text, Mode: domain.ModeProactive,
	}); err != nil {
		s.logger.Error("Could not record routine message", "routine", rt.ID, "error", err)
	} else {
		messageID = id
	}

	s.done(ctx, rt.ID, window, messageID)
	return true, nil
}

func (s *Service) done(ctx context.Context, routineID int64, window time.Time, messageID int64) {
	if err := s.routines.MarkDone(ctx, routineID, window, messageID); err != nil {
		s.logger.Error("Could not mark routine done", "routine", routineID, "error", err)
	}
}

func (s *Service) fail(ctx context.Context, routineID int64, window time.Time, cause error) {
	if err := s.routines.MarkFailed(ctx, routineID, window, cause.Error()); err != nil {
		s.logger.Error("Could not mark routine failed", "routine", routineID, "error", err)
	}
}

// Validate exposes the cron rail to callers outside the service (the
// create_routine tool): it checks expr against the once-per-hour minimum in the
// service's timezone.
func (s *Service) Validate(expr string, from time.Time) error {
	return Validate(expr, s.loc, from)
}

// Validate parses expr and rejects expressions that fire more than once per
// hour. It walks Next up to a year so irregular lists are covered, not just
// the first gap.
func Validate(expr string, loc *time.Location, from time.Time) error {
	sched, err := parseSchedule(expr, loc)
	if err != nil {
		return err
	}

	from = from.In(loc).Truncate(time.Second)
	first := sched.Next(from)
	if first.IsZero() {
		return fmt.Errorf("cron %q never fires", expr)
	}

	deadline := from.Add(validationHorizon)
	prev := first
	for i := 0; i < maxValidationSteps; i++ {
		next := sched.Next(prev)
		if next.IsZero() || next.After(deadline) {
			return nil
		}
		if next.Sub(prev) < minInterval {
			return fmt.Errorf("cron %q fires more than once per hour; the minimum gap is 1 hour", expr)
		}
		prev = next
	}
	return nil
}

// parseSchedule parses a standard 5-field cron spec and evaluates it in loc.
// CRON_TZ/TZ prefixes are accepted and overridden by loc, the single source of
// truth for time. @every is rejected: it is duration-based, not wall-clock.
func parseSchedule(expr string, loc *time.Location) (cron.Schedule, error) {
	sched, err := cron.ParseStandard(expr)
	if err != nil {
		return nil, fmt.Errorf("invalid cron %q: %w", expr, err)
	}
	spec, ok := sched.(*cron.SpecSchedule)
	if !ok {
		return nil, fmt.Errorf("cron %q: @every is not supported; use a fixed time", expr)
	}
	spec.Location = loc
	return spec, nil
}

// isDue reports whether at (already truncated to the minute) is an activation
// of sched. Next is strictly-after, so we ask from one second before.
func isDue(sched cron.Schedule, at time.Time) bool {
	minute := at.Truncate(time.Minute)
	return sched.Next(minute.Add(-time.Second)).Equal(minute)
}

// expired reports whether at is after the routine's last allowed instant. The
// end is inclusive: a routine may fire exactly at EndsAt (its one-off window)
// and never again.
func expired(rt domain.Routine, at time.Time) bool {
	return rt.EndsAt != nil && at.After(*rt.EndsAt)
}

// latestMissed returns the most recent activation that should be recovered on
// startup, if any. It skips windows that already ran or that are older than
// catchUpLookback.
func latestMissed(sched cron.Schedule, now time.Time, last *time.Time, createdAt time.Time) (time.Time, bool) {
	from := now.Add(-catchUpLookback)
	if createdAt.After(from) {
		from = createdAt
	}

	latest := latestAtOrBefore(sched, from, now)
	if latest.IsZero() {
		return time.Time{}, false
	}
	if last != nil && !latest.After(*last) {
		return time.Time{}, false
	}
	if now.Sub(latest) > catchUpLookback {
		return time.Time{}, false
	}
	return latest, true
}

// latestAtOrBefore scans activations in (from, now] and returns the last one.
func latestAtOrBefore(sched cron.Schedule, from, now time.Time) time.Time {
	var latest time.Time
	t := from.Add(-time.Second)
	for i := 0; i < maxCatchUpSteps; i++ {
		next := sched.Next(t)
		if next.IsZero() || next.After(now) {
			break
		}
		latest = next
		t = next
	}
	return latest
}
