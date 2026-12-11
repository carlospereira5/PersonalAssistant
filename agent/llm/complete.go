package llm

import "context"

// Role identifies who produced a message in a stateless completion.
type Role string

const (
	RoleSystem    Role = "system"
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
	RoleTool      Role = "tool"
)

// Message is one turn of a stateless completion.
//
// The assistant uses ToolCalls when it asks to run tools; the tool turn
// answers with Content and the ToolCallID it refers to. Nothing is retained
// between calls: the caller owns the transcript.
type Message struct {
	Role       Role
	Content    string
	ToolCalls  []ToolCall
	ToolCallID string
}

// CompletionRequest is one stateless inference. System carries the assembled
// prompt; Messages carry the transcript.
type CompletionRequest struct {
	System      string
	Messages    []Message
	Tools       []ToolDef
	Model       string // optional override of the configured model
	Temperature float32

	// MaxTokens cap on the reply. Dejarlo en 0 es peligroso: OpenRouter
	// pre-autoriza el costo del peor caso (toda la ventana de salida del
	// modelo), y con un modelo de contexto largo el 402 "maximum cost exceeds
	// your available credits" aparece aunque el saldo alcance. Siempre setearlo.
	MaxTokens int
}

// Usage reports token consumption.
type Usage struct {
	PromptTokens     int
	CompletionTokens int
	TotalTokens      int
}

// CompletionResponse is what the model produced: either text, or tool calls,
// or both. FinishReason is "stop" on a complete reply and "length" when the
// max_tokens cap truncated it (reasoning models count reasoning against it).
type CompletionResponse struct {
	Text         string
	ToolCalls    []ToolCall
	Usage        Usage
	FinishReason string
}

// Completion is the stateless inference path. Unlike Session, it keeps no
// history and rebuilds the request on every activation.
type Completion interface {
	Complete(ctx context.Context, req CompletionRequest) (CompletionResponse, error)
}
