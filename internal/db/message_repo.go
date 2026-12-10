package db

import (
	"context"
	"fmt"
	"time"

	charm "github.com/charmbracelet/log"

	"github.com/carlospereira5/PersonalAssistant/internal/domain"
)

// MessageRepo stores the append-only conversation log.
type MessageRepo struct {
	store  *Store
	logger *charm.Logger
}

// NewMessageRepo builds a MessageRepo on top of the store.
func NewMessageRepo(store *Store) *MessageRepo {
	return &MessageRepo{store: store, logger: store.Logger.WithPrefix("Messages")}
}

var _ domain.MessageRepository = (*MessageRepo)(nil)

// Append writes one message and returns its id. An empty mode means a
// reactive turn, matching the column default.
func (r *MessageRepo) Append(ctx context.Context, m domain.Message) (int64, error) {
	at := m.At
	if at.IsZero() {
		at = time.Now()
	}
	mode := m.Mode
	if mode == "" {
		mode = domain.ModeReactive
	}

	res, err := r.store.ExecContext(ctx,
		`INSERT INTO messages (ts, role, content, mode) VALUES (?, ?, ?, ?)`,
		formatTime(at), string(m.Role), m.Content, string(mode),
	)
	if err != nil {
		return 0, fmt.Errorf("messages: append: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("messages: last id: %w", err)
	}
	return id, nil
}

// ListByDay returns the messages of one local day, in order.
func (r *MessageRepo) ListByDay(ctx context.Context, day time.Time, loc *time.Location) ([]domain.Message, error) {
	start, end := dayBounds(day, loc)
	return r.list(ctx, `WHERE ts >= ? AND ts < ? ORDER BY id`, formatTime(start), formatTime(end))
}

// ListSince returns every message at or after the given instant.
func (r *MessageRepo) ListSince(ctx context.Context, since time.Time) ([]domain.Message, error) {
	return r.list(ctx, `WHERE ts >= ? ORDER BY id`, formatTime(since))
}

// LastUserMessage returns the newest user turn, if any.
func (r *MessageRepo) LastUserMessage(ctx context.Context) (domain.Message, bool, error) {
	rows, err := r.store.QueryContext(ctx,
		`SELECT id, ts, role, content, mode FROM messages
		 WHERE role = 'user' ORDER BY ts DESC, id DESC LIMIT 1`)
	if err != nil {
		return domain.Message{}, false, fmt.Errorf("messages: last user: %w", err)
	}
	defer rows.Close()

	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return domain.Message{}, false, fmt.Errorf("messages: last user rows: %w", err)
		}
		return domain.Message{}, false, nil
	}

	var (
		m        domain.Message
		ts, role string
		mode     string
	)
	if err := rows.Scan(&m.ID, &ts, &role, &m.Content, &mode); err != nil {
		return domain.Message{}, false, fmt.Errorf("messages: last user scan: %w", err)
	}
	at, err := parseTime(ts)
	if err != nil {
		return domain.Message{}, false, err
	}
	m.At = at
	m.Role = domain.MessageRole(role)
	m.Mode = domain.Mode(mode)
	return m, true, nil
}

func (r *MessageRepo) list(ctx context.Context, filter string, args ...any) ([]domain.Message, error) {
	rows, err := r.store.QueryContext(ctx,
		`SELECT id, ts, role, content, mode FROM messages `+filter, args...)
	if err != nil {
		return nil, fmt.Errorf("messages: query: %w", err)
	}
	defer rows.Close()

	var out []domain.Message
	for rows.Next() {
		var (
			m        domain.Message
			ts, role string
			mode     string
		)
		if err := rows.Scan(&m.ID, &ts, &role, &m.Content, &mode); err != nil {
			return nil, fmt.Errorf("messages: scan: %w", err)
		}
		at, err := parseTime(ts)
		if err != nil {
			return nil, err
		}
		m.At = at
		m.Role = domain.MessageRole(role)
		m.Mode = domain.Mode(mode)
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("messages: rows: %w", err)
	}
	return out, nil
}
