package persistent

import (
	"context"
	"fmt"
	"time"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
	"github.com/AaronCheng1996/sendmemes-discord-bot/pkg/postgres"
	"github.com/jackc/pgx/v5"
)

// EventsRepo is the event outbox.
type EventsRepo struct {
	*postgres.Postgres
}

// NewEventsRepo -.
func NewEventsRepo(pg *postgres.Postgres) *EventsRepo {
	return &EventsRepo{Postgres: pg}
}

func scanEvent(row pgx.Row) (entity.Event, error) {
	var (
		e    entity.Event
		typ  string
		data string
	)
	if err := row.Scan(&e.ID, &typ, &data, &e.CreatedAt); err != nil {
		return entity.Event{}, err
	}

	e.Type, e.Data = entity.EventType(typ), []byte(data)

	return e, nil
}

// Append stores one event.
func (r *EventsRepo) Append(ctx context.Context, typ entity.EventType, data []byte) (entity.Event, error) {
	e, err := scanEvent(r.Pool.QueryRow(ctx,
		`INSERT INTO events (type, data) VALUES ($1, $2::jsonb) RETURNING id, type, data::text, created_at`,
		string(typ), string(data)))
	if err != nil {
		return entity.Event{}, fmt.Errorf("EventsRepo - Append: %w", err)
	}

	return e, nil
}

// After returns the events after an id, oldest first.
func (r *EventsRepo) After(ctx context.Context, after int64, types []entity.EventType, limit int) ([]entity.Event, error) {
	names := make([]string, len(types))
	for i, t := range types {
		names[i] = string(t)
	}

	rows, err := r.Pool.Query(ctx,
		`SELECT id, type, data::text, created_at FROM events
		 WHERE id > $1 AND (cardinality($2::text[]) = 0 OR type = ANY($2::text[]))
		 ORDER BY id ASC LIMIT $3`,
		after, names, limit)
	if err != nil {
		return nil, fmt.Errorf("EventsRepo - After: %w", err)
	}
	defer rows.Close()

	out := make([]entity.Event, 0)

	for rows.Next() {
		e, scanErr := scanEvent(rows)
		if scanErr != nil {
			return nil, fmt.Errorf("EventsRepo - After - Scan: %w", scanErr)
		}

		out = append(out, e)
	}

	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("EventsRepo - After - rows.Err: %w", err)
	}

	return out, nil
}

// LatestID is the newest event's id.
func (r *EventsRepo) LatestID(ctx context.Context) (int64, error) {
	var id int64
	if err := r.Pool.QueryRow(ctx, `SELECT COALESCE(MAX(id), 0) FROM events`).Scan(&id); err != nil {
		return 0, fmt.Errorf("EventsRepo - LatestID: %w", err)
	}

	return id, nil
}

// DeleteBefore removes the events older than t.
func (r *EventsRepo) DeleteBefore(ctx context.Context, t time.Time) (int64, error) {
	tag, err := r.Pool.Exec(ctx, `DELETE FROM events WHERE created_at < $1`, t)
	if err != nil {
		return 0, fmt.Errorf("EventsRepo - DeleteBefore: %w", err)
	}

	return tag.RowsAffected(), nil
}
