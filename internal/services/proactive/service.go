// Package proactive runs the hourly tick: it decides, once per local hour
// inside the allowed window, whether the agent should start a conversation.
// The decision belongs to the model; this package only enforces the rail.
package proactive

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	charm "github.com/charmbracelet/log"

	"github.com/carlospereira5/PersonalAssistant/agent/assembly"
	"github.com/carlospereira5/PersonalAssistant/agent/llm"
	"github.com/carlospereira5/PersonalAssistant/internal/domain"
	"github.com/carlospereira5/PersonalAssistant/internal/services/jsonout"
)

// Reason explains what the tick did. It is logged and tested, never shown.
type Reason string

const (
	ReasonSent           Reason = "sent"
	ReasonOutsideWindow  Reason = "outside_window"
	ReasonAlreadyRan     Reason = "already_ran"
	ReasonQuotaExhausted Reason = "quota_exhausted"
	ReasonModelSkip      Reason = "model_skip"
	ReasonEmptyReply     Reason = "empty_reply"
	ReasonTruncated      Reason = "truncated"
	ReasonDuplicateTopic Reason = "duplicate_topic"

	// maxTokensProactive: un proactivo son dos o tres frases, pero los modelos
	// con razonamiento gastan tokens ocultos antes de emitir el JSON. Con 220
	// la respuesta se cortaba a mitad del JSON (finish=length) y el fallback
	// crudo mandaba basura al usuario. 1000 deja lugar al razonamiento (medido:
	// ~560 en un caso real) y sigue acotando el costo: es un tope explícito,
	// no la ventana de salida entera.
	maxTokensProactive = 1000
)

// Result is the outcome of one hourly evaluation.
type Result struct {
	Reason  Reason
	Topic   string
	Expired int64
}

// Sent reports whether a message went out.
func (r Result) Sent() bool { return r.Reason == ReasonSent }

// PromptBuilder assembles the system prompt for one activation.
type PromptBuilder interface {
	Build(ctx context.Context, mode assembly.Mode, now time.Time) (string, error)
}

// Outbound delivers a message to the user.
type Outbound func(ctx context.Context, text string) error

// Config wires the hourly tick.
type Config struct {
	Prompts     PromptBuilder
	Completion  llm.Completion
	Messages    domain.MessageRepository
	Initiatives domain.InitiativeRepository
	Ticks       domain.TickRepository
	Outbound    Outbound
	Location    *time.Location
	Now         func() time.Time
	Temperature float64
	Logger      *charm.Logger
}

// Service evaluates one hour at a time. All state lives in the store.
type Service struct {
	prompts     PromptBuilder
	completion  llm.Completion
	messages    domain.MessageRepository
	initiatives domain.InitiativeRepository
	ticks       domain.TickRepository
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
		return nil, fmt.Errorf("proactive: Prompts is required")
	case cfg.Completion == nil:
		return nil, fmt.Errorf("proactive: Completion is required")
	case cfg.Messages == nil:
		return nil, fmt.Errorf("proactive: Messages is required")
	case cfg.Initiatives == nil:
		return nil, fmt.Errorf("proactive: Initiatives is required")
	case cfg.Ticks == nil:
		return nil, fmt.Errorf("proactive: Ticks is required")
	case cfg.Outbound == nil:
		return nil, fmt.Errorf("proactive: Outbound is required")
	case cfg.Location == nil:
		return nil, fmt.Errorf("proactive: Location is required")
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
		messages:    cfg.Messages,
		initiatives: cfg.Initiatives,
		ticks:       cfg.Ticks,
		outbound:    cfg.Outbound,
		loc:         cfg.Location,
		now:         now,
		temperature: temperature,
		logger:      logger.WithPrefix("Proactive"),
	}, nil
}

// Run evaluates the hour containing at. It is idempotent per window: a second
// call for the same hour returns ReasonAlreadyRan without calling the model.
func (s *Service) Run(ctx context.Context, at time.Time) (Result, error) {
	at = at.In(s.loc)
	hour := at.Hour()
	if hour < domain.ProactiveWindowStartHour || hour >= domain.ProactiveWindowEndHour {
		return Result{Reason: ReasonOutsideWindow}, nil
	}

	window := time.Date(at.Year(), at.Month(), at.Day(), hour, 0, 0, 0, s.loc)

	claimed, err := s.ticks.Claim(ctx, domain.TickHourly, window)
	if err != nil {
		return Result{}, fmt.Errorf("proactive: claim: %w", err)
	}
	if !claimed {
		return Result{Reason: ReasonAlreadyRan}, nil
	}

	result, err := s.evaluate(ctx, at)
	if err != nil {
		s.fail(ctx, window, err)
		return result, err
	}
	if err := s.ticks.MarkDone(ctx, domain.TickHourly, window); err != nil {
		return result, fmt.Errorf("proactive: mark done: %w", err)
	}
	return result, nil
}

// NoteReply closes the newest pending initiative when the user answers. A
// reply is the only signal that a proactive message landed, and the spacing
// signal in the prompt depends on it.
func (s *Service) NoteReply(ctx context.Context, at time.Time) error {
	recent, err := s.initiatives.Last(ctx, 1)
	if err != nil {
		return fmt.Errorf("proactive: last initiative: %w", err)
	}
	if len(recent) == 0 || recent[0].Status != domain.InitiativePending {
		return nil
	}
	if err := s.initiatives.MarkAnswered(ctx, recent[0].ID, at); err != nil {
		return fmt.Errorf("proactive: mark answered: %w", err)
	}
	return nil
}

// PreviewResult is the outcome of a dry-run tick. Preview never claims the
// window, consumes quota, sends or records anything: it only assembles the
// real prompt (today's conversation included) and asks the model what it would
// decide.
type PreviewResult struct {
	Prompt       string
	Raw          string
	Reason       Reason
	Topic        string
	Message      string
	WouldSend    bool
	FinishReason string
	Usage        llm.Usage
}

// Preview asks the model for a proactive decision using the stored context,
// with no side effect. It exists so an operator can test the tick against the
// real day's conversation without sending a WhatsApp message.
func (s *Service) Preview(ctx context.Context, at time.Time) (PreviewResult, error) {
	system, err := s.prompts.Build(ctx, assembly.ModeProactive, at)
	if err != nil {
		return PreviewResult{}, fmt.Errorf("proactive: assemble: %w", err)
	}

	resp, err := s.completion.Complete(ctx, llm.CompletionRequest{
		System:      system,
		Messages:    []llm.Message{{Role: llm.RoleUser, Content: "Evaluación proactiva."}},
		Temperature: float32(s.temperature),
		MaxTokens:   maxTokensProactive,
	})
	if err != nil {
		return PreviewResult{}, fmt.Errorf("proactive: completion: %w", err)
	}

	out := PreviewResult{
		Prompt:       system,
		Raw:          strings.TrimSpace(resp.Text),
		FinishReason: resp.FinishReason,
		Usage:        resp.Usage,
	}
	if resp.FinishReason == "length" {
		out.Reason = ReasonTruncated
		return out, nil
	}
	switch {
	case out.Raw == "":
		out.Reason = ReasonEmptyReply
	case strings.EqualFold(out.Raw, "SKIP"):
		out.Reason = ReasonModelSkip
	default:
		payload := s.parse(out.Raw)
		out.Topic, out.Message = payload.Topic, payload.Message
		if payload.Message == "" {
			out.Reason = ReasonEmptyReply
		} else {
			out.Reason = ReasonSent
			out.WouldSend = true
		}
	}
	return out, nil
}

// evaluate is the body of the tick, already inside a claimed window.
func (s *Service) evaluate(ctx context.Context, at time.Time) (Result, error) {
	// Expiry is housekeeping and runs even when the quota is full: a pending
	// initiative older than 24h must become expired regardless.
	expired, err := s.initiatives.ExpireOlderThan(ctx, at.Add(-domain.InitiativeExpiry))
	if err != nil {
		return Result{}, fmt.Errorf("proactive: expire: %w", err)
	}

	used, err := s.initiatives.CountByDay(ctx, at, s.loc)
	if err != nil {
		return Result{}, fmt.Errorf("proactive: count: %w", err)
	}
	if used >= domain.MaxProactivePerDay {
		// The rail says: at the ceiling, do not pay for an inference.
		s.logger.Info("Quota exhausted", "used", used, "expired", expired)
		return Result{Reason: ReasonQuotaExhausted, Expired: expired}, nil
	}

	system, err := s.prompts.Build(ctx, assembly.ModeProactive, at)
	if err != nil {
		return Result{}, fmt.Errorf("proactive: assemble: %w", err)
	}

	resp, err := s.completion.Complete(ctx, llm.CompletionRequest{
		System: system,
		// The whole context is in the system prompt. This fixed turn keeps the
		// request well formed and the prompt prefix cacheable.
		Messages:    []llm.Message{{Role: llm.RoleUser, Content: "Evaluación proactiva."}},
		Temperature: float32(s.temperature),
		MaxTokens:   maxTokensProactive,
	})
	if err != nil {
		return Result{}, fmt.Errorf("proactive: completion: %w", err)
	}

	s.logger.Debug("Evaluated",
		"used", used,
		"prompt_tokens", resp.Usage.PromptTokens,
		"completion_tokens", resp.Usage.CompletionTokens)

	// A truncated reply is never trustworthy: the JSON is half-written and the
	// raw fallback would send it to the user verbatim. Drop it and retry next
	// window instead of delivering garbage.
	if resp.FinishReason == "length" {
		s.logger.Warn("Proactive reply truncated, not sending",
			"completion_tokens", resp.Usage.CompletionTokens,
			"max_tokens", maxTokensProactive)
		return Result{Reason: ReasonTruncated, Expired: expired}, nil
	}

	text := strings.TrimSpace(resp.Text)
	if text == "" {
		return Result{Reason: ReasonEmptyReply, Expired: expired}, nil
	}
	if strings.EqualFold(text, "SKIP") {
		return Result{Reason: ReasonModelSkip, Expired: expired}, nil
	}

	payload := s.parse(text)
	if payload.Message == "" {
		return Result{Reason: ReasonEmptyReply, Expired: expired}, nil
	}

	// The same topic twice in one day is a hard no. The check runs after the
	// model spoke, never before: it must not suppress the inference.
	today, err := s.initiatives.ListByDay(ctx, at, s.loc)
	if err != nil {
		return Result{}, fmt.Errorf("proactive: list today: %w", err)
	}
	if repeatTopic(today, payload.Topic) {
		s.logger.Info("Duplicate topic, not sending", "topic", payload.Topic)
		return Result{Reason: ReasonDuplicateTopic, Topic: payload.Topic, Expired: expired}, nil
	}

	if err := s.outbound(ctx, payload.Message); err != nil {
		return Result{Reason: ReasonSent, Topic: payload.Topic, Expired: expired},
			fmt.Errorf("proactive: deliver: %w", err)
	}

	// After a successful send, recording must never trigger a retry: a second
	// send of the same message is worse than a lost row. Failures are logged.
	s.record(ctx, payload, at)
	return Result{Reason: ReasonSent, Topic: payload.Topic, Expired: expired}, nil
}

type payload struct {
	Topic   string `json:"topic"`
	Message string `json:"message"`
}

// parse accepts the JSON contract and falls back to the raw text, which keeps
// a malformed response usable instead of dropping a decent message.
func (s *Service) parse(text string) payload {
	out, err := jsonout.Decode[payload](text)
	if err == nil && strings.TrimSpace(out.Message) != "" {
		if strings.TrimSpace(out.Topic) == "" {
			out.Topic = topicFrom(out.Message)
		}
		return out
	}
	return payload{Topic: topicFrom(text), Message: text}
}

func (s *Service) record(ctx context.Context, out payload, at time.Time) {
	sentAt := s.now()
	if _, err := s.messages.Append(ctx, domain.Message{
		At: sentAt, Role: domain.RoleAgent, Content: out.Message, Mode: domain.ModeProactive,
	}); err != nil {
		s.logger.Error("Could not record proactive message", "error", err)
	}
	if _, err := s.initiatives.Create(ctx, domain.Initiative{
		SentAt: sentAt, Topic: out.Topic, Message: out.Message, Status: domain.InitiativePending,
	}); err != nil {
		s.logger.Error("Could not record initiative", "error", err)
	}
}

func (s *Service) fail(ctx context.Context, window time.Time, cause error) {
	if err := s.ticks.MarkFailed(ctx, domain.TickHourly, window, cause.Error()); err != nil {
		s.logger.Error("Could not mark tick failed", "window", window, "error", err)
	}
}

// repeatTopic reports whether the topic was already used today. Comparison
// is normalized: models rephrase the same label slightly.
func repeatTopic(today []domain.Initiative, topic string) bool {
	normalized := normalizeTopic(topic)
	if normalized == "" {
		return false
	}
	for _, in := range today {
		if normalizeTopic(in.Topic) == normalized {
			return true
		}
	}
	return false
}

func normalizeTopic(topic string) string {
	topic = strings.ToLower(strings.Join(strings.Fields(topic), " "))
	const limit = 40
	if utf8.RuneCountInString(topic) <= limit {
		return topic
	}
	return string([]rune(topic)[:limit])
}

// topicFrom builds a short label for models that skip the JSON contract.
func topicFrom(text string) string {
	line := strings.TrimSpace(strings.SplitN(text, "\n", 2)[0])
	const limit = 80
	if utf8.RuneCountInString(line) <= limit {
		return line
	}
	return string([]rune(line)[:limit])
}
