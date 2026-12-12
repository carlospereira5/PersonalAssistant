package agent

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/carlospereira5/PersonalAssistant/agent/llm"
	"github.com/carlospereira5/PersonalAssistant/internal/domain"
)

// ToolRecallDay answers "what did I do on X". It reads the consolidated diary
// first and falls back to the raw messages, warning that no diary exists.
const ToolRecallDay = "recall_day"

// maxRecallMessages bounds the raw-message fallback so one old day cannot
// flood the context.
const maxRecallMessages = 40

// NewDiaryTools builds the read-only diary capability.
func NewDiaryTools(diary domain.DiaryRepository, messages domain.MessageRepository, loc *time.Location) []Tool {
	return []Tool{
		{
			Definition: llm.ToolDef{
				Name: ToolRecallDay,
				Description: "Returns what happened on a specific day. Prefers the consolidated diary entry " +
					"(summary, highlights and a timeline with local hours); " +
					"if the day has no diary, falls back to the raw conversation and says so. " +
					"Date format: YYYY-MM-DD in the user's local timezone.",
				Parameters: []llm.ParamDef{
					{Name: "day", Type: "string", Description: "Local date, YYYY-MM-DD"},
				},
				Required: []string{"day"},
			},
			Run: func(ctx context.Context, args map[string]any) (map[string]any, error) {
				value, ok := stringArg(args, "day")
				if !ok {
					return nil, fmt.Errorf("day is required, format YYYY-MM-DD")
				}
				day, err := time.ParseInLocation("2006-01-02", value, loc)
				if err != nil {
					return nil, fmt.Errorf("invalid day %q; use YYYY-MM-DD", value)
				}

				entry, err := diary.Get(ctx, day, loc)
				switch {
				case err == nil:
					timeline := make([]map[string]string, 0, len(entry.Timeline))
					for _, p := range entry.Timeline {
						timeline = append(timeline, map[string]string{"at": p.At, "text": p.Text})
					}
					return map[string]any{
						"day":        dayKey(day),
						"source":     "diary",
						"summary":    entry.Summary,
						"highlights": entry.Highlights,
						"timeline":   timeline,
					}, nil
				case !errors.Is(err, domain.ErrNotFound):
					return nil, fmt.Errorf("load diary entry: %w", err)
				}

				msgs, err := messages.ListByDay(ctx, day, loc)
				if err != nil {
					return nil, fmt.Errorf("load messages: %w", err)
				}

				out := map[string]any{
					"day":     dayKey(day),
					"source":  "messages",
					"warning": "no hay diario consolidado para ese día",
					"count":   len(msgs),
				}

				turns := make([]map[string]any, 0, len(msgs))
				for i, m := range msgs {
					if i >= maxRecallMessages {
						break
					}
					turns = append(turns, map[string]any{
						"at":      m.At.In(loc).Format("15:04"),
						"role":    string(m.Role),
						"content": m.Content,
					})
				}
				out["messages"] = turns
				return out, nil
			},
		},
	}
}

func dayKey(day time.Time) string {
	return day.Format("2006-01-02")
}
