package llm

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/sashabaranov/go-openai"
)

func TestToOpenAIMessagesWiresToolCallsByID(t *testing.T) {
	messages := []Message{
		{Role: RoleUser, Content: "creá una tarea"},
		{
			Role:    RoleAssistant,
			Content: "",
			ToolCalls: []ToolCall{{
				ID: "call-1", Name: "create_task",
				Args: map[string]any{"name": "pagar alquiler"},
			}},
		},
		{Role: RoleTool, ToolCallID: "call-1", Content: `{"id":7}`},
	}

	got, err := toOpenAIMessages("system prompt", messages)
	if err != nil {
		t.Fatalf("convert: %v", err)
	}
	if len(got) != 4 {
		t.Fatalf("got %d messages, want 4", len(got))
	}
	if got[0].Role != openai.ChatMessageRoleSystem || got[0].Content != "system prompt" {
		t.Fatalf("system message wrong: %+v", got[0])
	}
	if len(got[2].ToolCalls) != 1 || got[2].ToolCalls[0].ID != "call-1" {
		t.Fatalf("assistant tool call wrong: %+v", got[2])
	}
	if got[2].ToolCalls[0].Function.Name != "create_task" {
		t.Fatalf("tool name wrong: %+v", got[2].ToolCalls[0])
	}
	if got[3].Role != openai.ChatMessageRoleTool || got[3].ToolCallID != "call-1" {
		t.Fatalf("tool result wrong: %+v", got[3])
	}
}

func TestToOpenAIMessagesRejectsToolWithoutID(t *testing.T) {
	_, err := toOpenAIMessages("", []Message{{Role: RoleTool, Content: "{}"}})
	if err == nil {
		t.Fatal("expected error for tool message without ToolCallID")
	}
}

func TestToOpenAIMessagesEmptyArgsBecomeEmptyObject(t *testing.T) {
	got, err := toOpenAIMessages("", []Message{{
		Role:      RoleAssistant,
		ToolCalls: []ToolCall{{ID: "c1", Name: "get_time"}},
	}})
	if err != nil {
		t.Fatalf("convert: %v", err)
	}
	if args := got[0].ToolCalls[0].Function.Arguments; args != "{}" {
		t.Fatalf("arguments = %q, want {}", args)
	}
}

func TestToOpenAIToolsBuildsSchema(t *testing.T) {
	tools := []ToolDef{
		{
			Name:        "create_task",
			Description: "Creates a task",
			Parameters: []ParamDef{
				{Name: "name", Type: "string", Description: "Task name"},
				{Name: "tags", Type: "array", Items: "string", Description: "Tags"},
				{Name: "priority", Type: "string", Description: "Priority", Enum: []string{"low", "high"}},
			},
			Required: []string{"name"},
		},
		{Name: "web_search", ServerTool: "openrouter:web_search"},
	}

	got, err := toOpenAITools(tools)
	if err != nil {
		t.Fatalf("convert: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("got %d tools, want 2", len(got))
	}
	if got[1].Type != openai.ToolType("openrouter:web_search") {
		t.Fatalf("server tool type = %q", got[1].Type)
	}

	var schema struct {
		Type       string                    `json:"type"`
		Properties map[string]map[string]any `json:"properties"`
		Required   []string                  `json:"required"`
	}
	schemaBytes, ok := got[0].Function.Parameters.(json.RawMessage)
	if !ok {
		t.Fatalf("parameters are %T, want json.RawMessage", got[0].Function.Parameters)
	}
	if err := json.Unmarshal(schemaBytes, &schema); err != nil {
		t.Fatalf("schema is not valid JSON: %v", err)
	}
	if schema.Type != "object" {
		t.Fatalf("schema type = %q", schema.Type)
	}
	if schema.Properties["tags"]["type"] != "array" {
		t.Fatalf("tags param wrong: %+v", schema.Properties["tags"])
	}
	if _, ok := schema.Properties["priority"]["enum"]; !ok {
		t.Fatal("priority enum missing")
	}
	if len(schema.Required) != 1 || schema.Required[0] != "name" {
		t.Fatalf("required = %v", schema.Required)
	}
}

func TestToOpenAIToolsEmpty(t *testing.T) {
	got, err := toOpenAITools(nil)
	if err != nil {
		t.Fatalf("convert: %v", err)
	}
	if got != nil {
		t.Fatalf("got %v, want nil", got)
	}
}

// captureBody starts a fake OpenAI endpoint that records the JSON body of the
// first chat completion and answers with a minimal valid payload.
func captureBody(t *testing.T, body *map[string]any) *OpenAILLM {
	t.Helper()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(body); err != nil {
			t.Errorf("decode request: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"1","object":"chat.completion","created":1,"model":"m",` +
			`"choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],` +
			`"usage":{"prompt_tokens":3,"completion_tokens":1,"total_tokens":4}}`))
	}))
	t.Cleanup(server.Close)

	cfg := openai.DefaultConfig("test-key")
	cfg.BaseURL = server.URL + "/v1"
	return NewOpenAILLM(openai.NewClientWithConfig(cfg), "m", "m", nil)
}

func TestCompleteSendsMaxTokens(t *testing.T) {
	var body map[string]any
	client := captureBody(t, &body)

	if _, err := client.Complete(context.Background(), CompletionRequest{
		System:    "sistema",
		Messages:  []Message{{Role: RoleUser, Content: "hola"}},
		MaxTokens: 700,
	}); err != nil {
		t.Fatalf("Complete: %v", err)
	}

	got, ok := body["max_tokens"]
	if !ok {
		t.Fatal("max_tokens missing from the wire request")
	}
	if want := float64(700); got != want {
		t.Fatalf("max_tokens = %v, want %v", got, want)
	}
}

func TestCompleteOmitsMaxTokensWhenZero(t *testing.T) {
	var body map[string]any
	client := captureBody(t, &body)

	if _, err := client.Complete(context.Background(), CompletionRequest{
		System:   "sistema",
		Messages: []Message{{Role: RoleUser, Content: "hola"}},
	}); err != nil {
		t.Fatalf("Complete: %v", err)
	}

	if _, ok := body["max_tokens"]; ok {
		t.Fatal("max_tokens should be omitted when zero")
	}
}

func TestToOpenAIToolsServerToolKeepsItsType(t *testing.T) {
	got, err := toOpenAITools([]ToolDef{{ServerTool: "openrouter:web_search"}})
	if err != nil {
		t.Fatalf("convert: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("got %d tools, want 1", len(got))
	}
	if string(got[0].Type) != "openrouter:web_search" {
		t.Fatalf("type = %q", got[0].Type)
	}
	if got[0].Function != nil {
		t.Fatalf("server tools carry no function: %+v", got[0].Function)
	}
}
