package persistent

import (
	"context"
	"errors"
	"fmt"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
	"github.com/AaronCheng1996/sendmemes-discord-bot/pkg/postgres"
	"github.com/jackc/pgx/v5"
)

// WebhooksRepo stores the webhooks.
type WebhooksRepo struct {
	*postgres.Postgres
}

// NewWebhooksRepo -.
func NewWebhooksRepo(pg *postgres.Postgres) *WebhooksRepo {
	return &WebhooksRepo{Postgres: pg}
}

const webhookColumns = `id, name, url, secret, event_types, enabled, last_event_id, failures, next_attempt_at,
	last_status, last_error, last_delivered_at, created_at, updated_at`

func scanWebhook(row pgx.Row) (entity.Webhook, error) {
	var (
		w     entity.Webhook
		types []string
	)
	if err := row.Scan(&w.ID, &w.Name, &w.URL, &w.Secret, &types, &w.Enabled, &w.Cursor, &w.Failures, &w.NextAttemptAt,
		&w.LastStatus, &w.LastError, &w.LastDeliveredAt, &w.CreatedAt, &w.UpdatedAt); err != nil {
		return entity.Webhook{}, err
	}

	w.EventTypes = make([]entity.EventType, len(types))
	for i, t := range types {
		w.EventTypes[i] = entity.EventType(t)
	}

	return w, nil
}

func eventTypeNames(types []entity.EventType) []string {
	out := make([]string, len(types))
	for i, t := range types {
		out[i] = string(t)
	}

	return out
}

// List returns every webhook, oldest first.
func (r *WebhooksRepo) List(ctx context.Context) ([]entity.Webhook, error) {
	rows, err := r.Pool.Query(ctx, `SELECT `+webhookColumns+` FROM webhooks ORDER BY id ASC`)
	if err != nil {
		return nil, fmt.Errorf("WebhooksRepo - List: %w", err)
	}
	defer rows.Close()

	out := make([]entity.Webhook, 0)

	for rows.Next() {
		w, scanErr := scanWebhook(rows)
		if scanErr != nil {
			return nil, fmt.Errorf("WebhooksRepo - List - Scan: %w", scanErr)
		}

		out = append(out, w)
	}

	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("WebhooksRepo - List - rows.Err: %w", err)
	}

	return out, nil
}

// Get returns one webhook.
func (r *WebhooksRepo) Get(ctx context.Context, id int64) (entity.Webhook, bool, error) {
	w, err := scanWebhook(r.Pool.QueryRow(ctx, `SELECT `+webhookColumns+` FROM webhooks WHERE id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return entity.Webhook{}, false, nil
	}
	if err != nil {
		return entity.Webhook{}, false, fmt.Errorf("WebhooksRepo - Get: %w", err)
	}

	return w, true, nil
}

// Create inserts a webhook, starting its cursor where w says.
func (r *WebhooksRepo) Create(ctx context.Context, w entity.Webhook) (entity.Webhook, error) {
	out, err := scanWebhook(r.Pool.QueryRow(ctx,
		`INSERT INTO webhooks (name, url, secret, event_types, enabled, last_event_id)
		 VALUES ($1, $2, $3, $4, $5, $6) RETURNING `+webhookColumns,
		w.Name, w.URL, w.Secret, eventTypeNames(w.EventTypes), w.Enabled, w.Cursor))
	if err != nil {
		return entity.Webhook{}, fmt.Errorf("WebhooksRepo - Create: %w", err)
	}

	return out, nil
}

// Update writes the settings of a webhook.
func (r *WebhooksRepo) Update(ctx context.Context, w entity.Webhook) (entity.Webhook, error) {
	out, err := scanWebhook(r.Pool.QueryRow(ctx,
		`UPDATE webhooks SET name = $2, url = $3, secret = $4, event_types = $5, enabled = $6, updated_at = NOW()
		 WHERE id = $1 RETURNING `+webhookColumns,
		w.ID, w.Name, w.URL, w.Secret, eventTypeNames(w.EventTypes), w.Enabled))
	if err != nil {
		return entity.Webhook{}, fmt.Errorf("WebhooksRepo - Update: %w", err)
	}

	return out, nil
}

// Delete removes a webhook.
func (r *WebhooksRepo) Delete(ctx context.Context, id int64) (bool, error) {
	tag, err := r.Pool.Exec(ctx, `DELETE FROM webhooks WHERE id = $1`, id)
	if err != nil {
		return false, fmt.Errorf("WebhooksRepo - Delete: %w", err)
	}

	return tag.RowsAffected() > 0, nil
}

// SaveDelivery writes the delivery state.
func (r *WebhooksRepo) SaveDelivery(ctx context.Context, w *entity.Webhook) error {
	if _, err := r.Pool.Exec(ctx,
		`UPDATE webhooks SET last_event_id = $2, failures = $3, next_attempt_at = $4, last_status = $5, last_error = $6,
		 last_delivered_at = $7 WHERE id = $1`,
		w.ID, w.Cursor, w.Failures, w.NextAttemptAt, w.LastStatus, w.LastError, w.LastDeliveredAt); err != nil {
		return fmt.Errorf("WebhooksRepo - SaveDelivery: %w", err)
	}

	return nil
}
