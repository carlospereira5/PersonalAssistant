package db

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	charm "github.com/charmbracelet/log"

	"github.com/carlospereira5/PersonalAssistant/internal/domain"
)

// InitiativeRepo stores proactive messages and answers the daily quota.
type InitiativeRepo struct {
	store  *Store
	logger *charm.Logger
}

// NewInitiativeRepo builds an InitiativeRepo on top of the store.
func NewInitiativeRepo(store *Store) *InitiativeRepo {
	return &InitiativeRepo{store: store, logger: store.Logger.WithPrefix("Initiatives")}
}

var _ domain.InitiativeRepository = (*InitiativeRepo)(nil)

// Create records a proactive message as pending.
func (r *InitiativeRepo) Create(ctx context.Context, in domain.Initiative) (int64, error) {
	sentAt := in.SentAt
	if sentAt.IsZero() {
		sentAt = time.Now()
	}
	status := in.Status
	if status == "" {
		status = domain.InitiativePending
	}

	res, err := r.store.ExecContext(ctx,
		`INSERT INTO initiatives (sent_at, topic, message, status) VALUES (?, ?, ?, ?)`,
		formatTime(sentAt), in.Topic, in.Message, string(status),
	)
	if err != nil {
		return 0, fmt.Errorf("initiatives: create: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("initiatives: last id: %w", err)
	}
	return id, nil
}

// ListByDay returns the initiatives sent on one local day.
func (r *InitiativeRepo) ListByDay(ctx context.Context, day time.Time, loc *time.Location) ([]domain.Initiative, error) {
	start, end := dayBounds(day, loc)
	rows, err := r.store.QueryContext(ctx,
		`SELECT id, sent_at, topic, message, status, answered_at FROM initiatives
		 WHERE sent_at >= ? AND sent_at < ? ORDER BY id`,
		formatTime(start), formatTime(end))
	if err != nil {
		return nil, fmt.Errorf("initiatives: query: %w", err)
	}
	defer rows.Close()

	var out []domain.Initiative
	for rows.Next() {
		in, err := scanInitiative(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, in)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("initiatives: rows: %w", err)
	}
	return out, nil
}

// Last returns the newest initiatives, most recent first.
func (r *InitiativeRepo) Last(ctx context.Context, limit int) ([]domain.Initiative, error) {
	if limit <= 0 {
		return nil, nil
	}
	rows, err := r.store.QueryContext(ctx,
		`SELECT id, sent_at, topic, message, status, answered_at FROM initiatives
		 ORDER BY sent_at DESC, id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, fmt.Errorf("initiatives: last query: %w", err)
	}
	defer rows.Close()

	var out []domain.Initiative
	for rows.Next() {
		in, err := scanInitiative(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, in)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("initiatives: last rows: %w", err)
	}
	return out, nil
}

// CountByDay reports how many proactive messages were sent on a local day.
// This is the quota check: it runs before any inference.
func (r *InitiativeRepo) CountByDay(ctx context.Context, day time.Time, loc *time.Location) (int, error) {
	start, end := dayBounds(day, loc)
	var count int
	err := r.store.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM initiatives WHERE sent_at >= ? AND sent_at < ?`,
		formatTime(start), formatTime(end)).Scan(&count)
	if err != nil {
		return 0, fmt.Errorf("initiatives: count: %w", err)
	}
	return count, nil
}

// MarkAnswered closes an initiative the user replied to.
func (r *InitiativeRepo) MarkAnswered(ctx context.Context, id int64, at time.Time) error {
	res, err := r.store.ExecContext(ctx,
		`UPDATE initiatives SET status = 'answered', answered_at = ? WHERE id = ?`,
		formatTime(at), id)
	if err != nil {
		return fmt.Errorf("initiatives: mark answered %d: %w", id, err)
	}
	return requireRow(res, "initiatives", id)
}

// ExpireOlderThan expires every pending initiative sent before the cutoff.
// Unanswered initiatives are never re-asked, so this is terminal.
func (r *InitiativeRepo) ExpireOlderThan(ctx context.Context, cutoff time.Time) (int64, error) {
	res, err := r.store.ExecContext(ctx,
		`UPDATE initiatives SET status = 'expired'
		 WHERE status = 'pending' AND sent_at < ?`,
		formatTime(cutoff))
	if err != nil {
		return 0, fmt.Errorf("initiatives: expire: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("initiatives: expire rows: %w", err)
	}
	return affected, nil
}

func scanInitiative(row interface{ Scan(...any) error }) (domain.Initiative, error) {
	var (
		in         domain.Initiative
		sentAt     string
		status     string
		answeredAt sql.NullString
	)
	if err := row.Scan(&in.ID, &sentAt, &in.Topic, &in.Message, &status, &answeredAt); err != nil {
		return domain.Initiative{}, err
	}
	at, err := parseTime(sentAt)
	if err != nil {
		return domain.Initiative{}, err
	}
	in.SentAt = at
	in.Status = domain.InitiativeStatus(status)
	if answeredAt.Valid {
		answered, err := parseTime(answeredAt.String)
		if err != nil {
			return domain.Initiative{}, err
		}
		in.AnsweredAt = &answered
	}
	return in, nil
}
