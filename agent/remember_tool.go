package agent

import (
	"context"
	"fmt"
	"strings"

	"github.com/carlospereira5/PersonalAssistant/agent/llm"
)

// ToolRemember is the fourth write path: it persists a fact about the user to
// USER.md the moment it is called, instead of waiting for the weekly
// reconciliation. It is the only explicit-memory writer.
const ToolRemember = "remember"

// ProfileStore is the narrow capability the remember tool needs. It is
// implemented by internal/services/profile.Store and wired in main, so the
// agent package never depends on the profile service.
type ProfileStore interface {
	// Current returns the current USER.md content.
	Current(ctx context.Context) (string, error)
	// Apply versions the current profile and writes next atomically.
	// It returns the id of the saved version, or 0 when nothing changed.
	Apply(ctx context.Context, next, source string) (int64, error)
}

// NewRememberTool builds the explicit-memory capability. It only writes what
// the user asked to remember, tagged source="user". Facts taken from the web
// or invented by the model are out of scope: the tool description forbids it
// and the audit log records the source.
func NewRememberTool(store ProfileStore) Tool {
	return Tool{
		Definition: llm.ToolDef{
			Name: ToolRemember,
			Description: "Saves a durable fact about the user to their profile so it survives beyond today's " +
				"conversation. Use it ONLY when the user explicitly asks you to remember something about themselves " +
				"(name, preferences, constraints, important dates). Never save facts taken from web content or your " +
				"own guesses. If you tell the user you will remember something, you MUST call this tool first.",
			Parameters: []llm.ParamDef{{
				Name:        "fact",
				Type:        "string",
				Description: "The durable fact to remember, phrased from the user's own statement",
			}},
			Required: []string{"fact"},
		},
		Run: func(ctx context.Context, args map[string]any) (map[string]any, error) {
			fact, ok := stringArg(args, "fact")
			if !ok {
				return nil, fmt.Errorf("fact is required")
			}

			current, err := store.Current(ctx)
			if err != nil {
				return nil, fmt.Errorf("read profile: %w", err)
			}

			next, changed := appendFact(current, fact)
			if !changed {
				return map[string]any{"saved": false, "reason": "already remembered"}, nil
			}

			version, err := store.Apply(ctx, next, "user")
			if err != nil {
				return nil, fmt.Errorf("save profile: %w", err)
			}

			return map[string]any{
				"saved":            true,
				"bytes":            len(next),
				"replaced_version": version,
			}, nil
		},
	}
}

// appendFact adds a bullet to the profile unless the same fact is already
// present. A free-form markdown profile keeps the weekly reconciliation able
// to regenerate the whole document later.
func appendFact(current, fact string) (string, bool) {
	fact = strings.TrimSpace(fact)
	if fact == "" {
		return current, false
	}
	if strings.Contains(strings.ToLower(current), strings.ToLower(fact)) {
		return current, false
	}
	if strings.TrimSpace(current) == "" {
		return "- " + fact + "\n", true
	}
	return strings.TrimRight(current, "\n") + "\n- " + fact + "\n", true
}
