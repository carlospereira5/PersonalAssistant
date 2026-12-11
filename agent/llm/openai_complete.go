package llm

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/sashabaranov/go-openai"
)

var _ Completion = (*OpenAILLM)(nil)

// Complete runs one stateless inference against the OpenAI-compatible client.
func (o *OpenAILLM) Complete(ctx context.Context, req CompletionRequest) (CompletionResponse, error) {
	model := o.model
	if req.Model != "" {
		model = req.Model
	}

	messages, err := toOpenAIMessages(req.System, req.Messages)
	if err != nil {
		return CompletionResponse{}, err
	}
	tools, err := toOpenAITools(req.Tools)
	if err != nil {
		return CompletionResponse{}, err
	}

	chat := openai.ChatCompletionRequest{
		Model:       model,
		Messages:    messages,
		Tools:       tools,
		Temperature: req.Temperature,
	}
	if req.MaxTokens > 0 {
		chat.MaxTokens = req.MaxTokens
	}

	resp, err := o.client.CreateChatCompletion(ctx, chat)
	if err != nil {
		return CompletionResponse{}, fmt.Errorf("openai completion: %w", err)
	}
	if len(resp.Choices) == 0 {
		return CompletionResponse{}, fmt.Errorf("openai completion: 0 choices")
	}

	msg := resp.Choices[0].Message
	out := CompletionResponse{
		Text:         msg.Content,
		FinishReason: string(resp.Choices[0].FinishReason),
		Usage: Usage{
			PromptTokens:     resp.Usage.PromptTokens,
			CompletionTokens: resp.Usage.CompletionTokens,
			TotalTokens:      resp.Usage.TotalTokens,
		},
	}

	for _, tc := range msg.ToolCalls {
		args, err := decodeToolArgs(tc.Function.Arguments)
		if err != nil {
			return CompletionResponse{}, err
		}
		out.ToolCalls = append(out.ToolCalls, ToolCall{
			ID:   tc.ID,
			Name: tc.Function.Name,
			Args: args,
		})
	}

	return out, nil
}

// toOpenAIMessages converts the stateless transcript. Tool turns must carry
// the ID of the call they answer.
func toOpenAIMessages(system string, messages []Message) ([]openai.ChatCompletionMessage, error) {
	out := make([]openai.ChatCompletionMessage, 0, len(messages)+1)
	if system != "" {
		out = append(out, openai.ChatCompletionMessage{
			Role:    openai.ChatMessageRoleSystem,
			Content: system,
		})
	}

	for _, m := range messages {
		switch m.Role {
		case RoleUser:
			out = append(out, openai.ChatCompletionMessage{
				Role:    openai.ChatMessageRoleUser,
				Content: m.Content,
			})

		case RoleAssistant:
			msg := openai.ChatCompletionMessage{
				Role:    openai.ChatMessageRoleAssistant,
				Content: m.Content,
			}
			for _, tc := range m.ToolCalls {
				args := "{}"
				if len(tc.Args) > 0 {
					encoded, err := json.Marshal(tc.Args)
					if err != nil {
						return nil, fmt.Errorf("encoding tool args for %q: %w", tc.Name, err)
					}
					args = string(encoded)
				}
				msg.ToolCalls = append(msg.ToolCalls, openai.ToolCall{
					ID:   tc.ID,
					Type: openai.ToolTypeFunction,
					Function: openai.FunctionCall{
						Name:      tc.Name,
						Arguments: args,
					},
				})
			}
			out = append(out, msg)

		case RoleTool:
			if m.ToolCallID == "" {
				return nil, fmt.Errorf("tool message without ToolCallID")
			}
			out = append(out, openai.ChatCompletionMessage{
				Role:       openai.ChatMessageRoleTool,
				Content:    m.Content,
				ToolCallID: m.ToolCallID,
			})

		default:
			return nil, fmt.Errorf("unsupported message role %q", m.Role)
		}
	}

	return out, nil
}

// toOpenAITools converts tool definitions. Server tools are forwarded as-is;
// the provider runs them on its side.
func toOpenAITools(tools []ToolDef) ([]openai.Tool, error) {
	if len(tools) == 0 {
		return nil, nil
	}

	out := make([]openai.Tool, len(tools))
	for i, t := range tools {
		if t.ServerTool != "" {
			out[i] = openai.Tool{Type: openai.ToolType(t.ServerTool)}
			continue
		}

		props := make(map[string]any, len(t.Parameters))
		for _, p := range t.Parameters {
			prop := map[string]any{"type": p.Type, "description": p.Description}
			if p.Items != "" {
				prop = map[string]any{
					"type":        "array",
					"items":       map[string]any{"type": p.Items},
					"description": p.Description,
				}
			} else if len(p.Enum) > 0 {
				prop["enum"] = p.Enum
			}
			props[p.Name] = prop
		}

		schema := map[string]any{"type": "object", "properties": props}
		if len(t.Required) > 0 {
			schema["required"] = t.Required
		}
		schemaBytes, err := json.Marshal(schema)
		if err != nil {
			return nil, fmt.Errorf("encoding tool schema %q: %w", t.Name, err)
		}

		out[i] = openai.Tool{
			Type: openai.ToolTypeFunction,
			Function: &openai.FunctionDefinition{
				Name:        t.Name,
				Description: t.Description,
				Parameters:  json.RawMessage(schemaBytes),
			},
		}
	}

	return out, nil
}

func decodeToolArgs(raw string) (map[string]any, error) {
	if raw == "" {
		return nil, nil
	}
	var args map[string]any
	if err := json.Unmarshal([]byte(raw), &args); err != nil {
		return nil, fmt.Errorf("decoding tool args: %w", err)
	}
	return args, nil
}
