package agent

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/carlospereira5/PersonalAssistant/agent/llm"
)

// Tool is one capability the model can invoke. Run receives the decoded
// arguments and returns a JSON-serializable result.
type Tool struct {
	Definition llm.ToolDef
	Run        func(ctx context.Context, args map[string]any) (map[string]any, error)
}

// Tools is the registry handed to the completion on every activation.
type Tools struct {
	defs   []llm.ToolDef
	byName map[string]Tool
}

// NewTools builds a registry. Duplicate or empty names are rejected here,
// because a silent overwrite would remove a capability without warning.
//
// A ToolDef with ServerTool set is not dispatched by us: the provider runs it
// inside the request (búsqueda web de OpenRouter). Va en las defs y no en el
// mapa de nombres.
func NewTools(tools ...Tool) (*Tools, error) {
	registry := &Tools{
		defs:   make([]llm.ToolDef, 0, len(tools)),
		byName: make(map[string]Tool, len(tools)),
	}

	for _, tool := range tools {
		if tool.Definition.ServerTool != "" {
			registry.defs = append(registry.defs, tool.Definition)
			continue
		}

		name := tool.Definition.Name
		if name == "" {
			return nil, fmt.Errorf("tools: a tool has no name")
		}
		if _, exists := registry.byName[name]; exists {
			return nil, fmt.Errorf("tools: duplicate tool %q", name)
		}
		registry.defs = append(registry.defs, tool.Definition)
		registry.byName[name] = tool
	}

	return registry, nil
}

// Names lists the registered tools, sorted.
func (t *Tools) Defs() []llm.ToolDef {
	return t.defs
}

// Names lists the registered tool names, sorted.
func (t *Tools) Names() []string {
	names := make([]string, 0, len(t.defs))
	for _, def := range t.defs {
		names = append(names, def.Name)
	}
	sort.Strings(names)
	return names
}

// Execute runs one tool call. Failures never abort the loop: they come back
// as {"error": ...} so the model can read the problem and decide what next.
func (t *Tools) Execute(ctx context.Context, call llm.ToolCall) map[string]any {
	tool, ok := t.byName[call.Name]
	if !ok {
		return map[string]any{
			"error": fmt.Sprintf("unknown tool %q; available: %s", call.Name, strings.Join(t.Names(), ", ")),
		}
	}

	result, err := runTool(ctx, tool, call.Args)
	if err != nil {
		return map[string]any{"error": err.Error()}
	}
	if result == nil {
		return map[string]any{}
	}
	return result
}

// runTool converts a panic into an error: a misbehaving tool must not take
// down the process.
func runTool(ctx context.Context, tool Tool, args map[string]any) (result map[string]any, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("tool %q panicked: %v", tool.Definition.Name, r)
		}
	}()
	return tool.Run(ctx, args)
}
