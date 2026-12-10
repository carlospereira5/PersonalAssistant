package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	charm "github.com/charmbracelet/log"

	"github.com/carlospereira5/PersonalAssistant/agent/assembly"
	"github.com/carlospereira5/PersonalAssistant/agent/llm"
	"github.com/carlospereira5/PersonalAssistant/internal/domain"
)

const (
	// DefaultMaxIterations bounds the tool loop. Each round is one inference;
	// five is enough for read-modify-write flows without runaway cost.
	DefaultMaxIterations = 5

	temperatureReactive = 0.3

	// maxTokensReactive caps one reply plus its tool call. A WhatsApp answer
	// never needs more, and an unbounded request makes the provider reserve
	// the worst-case cost.
	maxTokensReactive = 700

	// emptyResponse is sent when the model produces no text and no calls.
	emptyResponse = "No pude generar una respuesta. Probá de nuevo."
)

// Outbound delivers a message to the user. The harness owns delivery so it
// records the reply only after the send succeeds.
type Outbound func(ctx context.Context, text string) error

// PromptBuilder assembles the system prompt for one activation.
type PromptBuilder interface {
	Build(ctx context.Context, mode assembly.Mode, now time.Time) (string, error)
}

// MessageWriter is the write side of the conversation log.
type MessageWriter interface {
	Append(ctx context.Context, m domain.Message) (int64, error)
}

// Config wires the reactive path.
type Config struct {
	Prompts       PromptBuilder
	Completion    llm.Completion
	Tools         *Tools
	Messages      MessageWriter
	Outbound      Outbound
	Now           func() time.Time
	MaxIterations int
	Logger        *charm.Logger
}

// Harness runs one activation: assemble, infer, execute tools, deliver.
// It keeps no state between calls; the store is the state.
type Harness struct {
	prompts       PromptBuilder
	completion    llm.Completion
	tools         *Tools
	messages      MessageWriter
	outbound      Outbound
	now           func() time.Time
	maxIterations int
	logger        *charm.Logger
}

// New validates the wiring. A missing dependency would fail at runtime, after
// the user already sent a message, so it fails here instead.
func New(cfg Config) (*Harness, error) {
	switch {
	case cfg.Prompts == nil:
		return nil, fmt.Errorf("agent: Prompts is required")
	case cfg.Completion == nil:
		return nil, fmt.Errorf("agent: Completion is required")
	case cfg.Messages == nil:
		return nil, fmt.Errorf("agent: Messages is required")
	case cfg.Outbound == nil:
		return nil, fmt.Errorf("agent: Outbound is required")
	}

	tools := cfg.Tools
	if tools == nil {
		empty, err := NewTools()
		if err != nil {
			return nil, err
		}
		tools = empty
	}

	now := cfg.Now
	if now == nil {
		now = time.Now
	}
	maxIterations := cfg.MaxIterations
	if maxIterations <= 0 {
		maxIterations = DefaultMaxIterations
	}
	logger := cfg.Logger
	if logger == nil {
		logger = charm.Default()
	}

	return &Harness{
		prompts:       cfg.Prompts,
		completion:    cfg.Completion,
		tools:         tools,
		messages:      cfg.Messages,
		outbound:      cfg.Outbound,
		now:           now,
		maxIterations: maxIterations,
		logger:        logger.WithPrefix("Harness"),
	}, nil
}

// Chat answers one user message.
//
// Order matters: the prompt is assembled first (it reads today's history
// without this message), then the user turn is persisted before any
// inference, so a failed call never loses what the user wrote. The reply is
// recorded only after Outbound succeeds.
func (h *Harness) Chat(ctx context.Context, text string) (string, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return "", fmt.Errorf("agent: empty message")
	}

	now := h.now()

	system, err := h.prompts.Build(ctx, assembly.ModeReactive, now)
	if err != nil {
		return "", fmt.Errorf("agent: assemble prompt: %w", err)
	}

	if _, err := h.messages.Append(ctx, domain.Message{
		At: now, Role: domain.RoleUser, Content: text, Mode: domain.ModeReactive,
	}); err != nil {
		return "", fmt.Errorf("agent: record user message: %w", err)
	}

	history := []llm.Message{{Role: llm.RoleUser, Content: text}}
	for round := 0; round < h.maxIterations; round++ {
		resp, err := h.completion.Complete(ctx, llm.CompletionRequest{
			System:      system,
			Messages:    history,
			Tools:       h.tools.Defs(),
			Temperature: temperatureReactive,
			MaxTokens:   maxTokensReactive,
		})
		if err != nil {
			return "", fmt.Errorf("agent: completion: %w", err)
		}

		h.logger.Debug("Completion",
			"round", round,
			"prompt_tokens", resp.Usage.PromptTokens,
			"completion_tokens", resp.Usage.CompletionTokens,
			"tool_calls", len(resp.ToolCalls))

		if len(resp.ToolCalls) == 0 {
			return h.deliver(ctx, resp.Text)
		}

		history = append(history, llm.Message{
			Role:      llm.RoleAssistant,
			Content:   resp.Text,
			ToolCalls: resp.ToolCalls,
		})
		for _, call := range resp.ToolCalls {
			history = append(history, llm.Message{
				Role:       llm.RoleTool,
				ToolCallID: call.ID,
				Content:    encodeToolResult(h.tools.Execute(ctx, call)),
			})
		}
	}

	return "", fmt.Errorf("agent: no answer after %d tool rounds", h.maxIterations)
}

// deliver sends the reply and records it. An empty reply is replaced, never
// silently dropped: the user is waiting.
func (h *Harness) deliver(ctx context.Context, reply string) (string, error) {
	reply = strings.TrimSpace(reply)
	if reply == "" {
		reply = emptyResponse
	}

	if err := h.outbound(ctx, reply); err != nil {
		return reply, fmt.Errorf("agent: deliver reply: %w", err)
	}
	if _, err := h.messages.Append(ctx, domain.Message{
		At: h.now(), Role: domain.RoleAgent, Content: reply, Mode: domain.ModeReactive,
	}); err != nil {
		return reply, fmt.Errorf("agent: record reply: %w", err)
	}
	return reply, nil
}

func encodeToolResult(result map[string]any) string {
	encoded, err := json.Marshal(result)
	if err != nil {
		return fmt.Sprintf(`{"error":%q}`, err.Error())
	}
	return string(encoded)
}
