package agent

import (
	"context"
	"testing"

	"github.com/carlospereira5/PersonalAssistant/agent/llm"
)

func TestServerToolNeedsNoNameAndIsNotDispatchable(t *testing.T) {
	registry, err := NewTools(NewWebSearch())
	if err != nil {
		t.Fatalf("NewTools: %v", err)
	}

	defs := registry.Defs()
	if len(defs) != 1 || defs[0].ServerTool != WebSearchName {
		t.Fatalf("defs = %+v", defs)
	}
	// El proveedor lo ejecuta: no figura entre las tools locales.
	for _, name := range registry.Names() {
		if name == WebSearchName {
			t.Fatalf("server tool listed as local: %v", registry.Names())
		}
	}

	// Si el proveedor algún día devuelve la llamada, no debe romper el loop.
	result := registry.Execute(context.Background(), llm.ToolCall{Name: WebSearchName})
	if _, ok := result["error"]; !ok {
		t.Fatalf("result = %v, want an error result", result)
	}
}

func TestLocalAndServerToolsCoexist(t *testing.T) {
	local := Tool{
		Definition: llm.ToolDef{Name: "ping", Description: "responde"},
		Run: func(context.Context, map[string]any) (map[string]any, error) {
			return map[string]any{"ok": true}, nil
		},
	}

	registry, err := NewTools(local, NewWebSearch())
	if err != nil {
		t.Fatalf("NewTools: %v", err)
	}
	if len(registry.Defs()) != 2 {
		t.Fatalf("defs = %+v", registry.Defs())
	}

	result := registry.Execute(context.Background(), llm.ToolCall{Name: "ping"})
	if result["ok"] != true {
		t.Fatalf("result = %v", result)
	}
}
