package persistent

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
	"github.com/AaronCheng1996/sendmemes-discord-bot/pkg/postgres"
	"github.com/jackc/pgx/v5"
)

// APIKeysRepo stores the per-client API keys.
type APIKeysRepo struct {
	*postgres.Postgres
}

// NewAPIKeysRepo -.
func NewAPIKeysRepo(pg *postgres.Postgres) *APIKeysRepo {
	return &APIKeysRepo{Postgres: pg}
}

//nolint:gosec // column names, not a credential
const apiKeyColumns = "id, name, prefix, scopes, created_by, created_at, last_used_at, revoked_at"

func scanAPIKey(row pgx.Row) (entity.APIKey, error) {
	var (
		k      entity.APIKey
		scopes []string
		used   *time.Time
		revok  *time.Time
	)
	if err := row.Scan(&k.ID, &k.Name, &k.Prefix, &scopes, &k.CreatedBy, &k.CreatedAt, &used, &revok); err != nil {
		return entity.APIKey{}, err
	}

	k.Scopes = make([]entity.APIScope, len(scopes))
	for i, s := range scopes {
		k.Scopes[i] = entity.APIScope(s)
	}
	k.LastUsedAt, k.RevokedAt = used, revok

	return k, nil
}

// Create inserts key under hash.
func (r *APIKeysRepo) Create(ctx context.Context, key entity.APIKey, hash string) (entity.APIKey, error) {
	scopes := make([]string, len(key.Scopes))
	for i, s := range key.Scopes {
		scopes[i] = string(s)
	}

	out, err := scanAPIKey(r.Pool.QueryRow(ctx,
		`INSERT INTO api_keys (name, prefix, key_hash, scopes, created_by) VALUES ($1, $2, $3, $4, $5) RETURNING `+apiKeyColumns,
		key.Name, key.Prefix, hash, scopes, key.CreatedBy))
	if err != nil {
		return entity.APIKey{}, fmt.Errorf("APIKeysRepo - Create: %w", err)
	}

	return out, nil
}

// List returns every key, newest first.
func (r *APIKeysRepo) List(ctx context.Context) ([]entity.APIKey, error) {
	rows, err := r.Pool.Query(ctx, `SELECT `+apiKeyColumns+` FROM api_keys ORDER BY id DESC`)
	if err != nil {
		return nil, fmt.Errorf("APIKeysRepo - List: %w", err)
	}
	defer rows.Close()

	out := make([]entity.APIKey, 0)

	for rows.Next() {
		k, scanErr := scanAPIKey(rows)
		if scanErr != nil {
			return nil, fmt.Errorf("APIKeysRepo - List - Scan: %w", scanErr)
		}

		out = append(out, k)
	}

	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("APIKeysRepo - List - rows.Err: %w", err)
	}

	return out, nil
}

// FindByHash returns the key stored under hash.
func (r *APIKeysRepo) FindByHash(ctx context.Context, hash string) (entity.APIKey, bool, error) {
	k, err := scanAPIKey(r.Pool.QueryRow(ctx, `SELECT `+apiKeyColumns+` FROM api_keys WHERE key_hash = $1`, hash))
	if errors.Is(err, pgx.ErrNoRows) {
		return entity.APIKey{}, false, nil
	}
	if err != nil {
		return entity.APIKey{}, false, fmt.Errorf("APIKeysRepo - FindByHash: %w", err)
	}

	return k, true, nil
}

// Revoke stamps revoked_at once.
func (r *APIKeysRepo) Revoke(ctx context.Context, id int64) (bool, error) {
	tag, err := r.Pool.Exec(ctx, `UPDATE api_keys SET revoked_at = COALESCE(revoked_at, NOW()) WHERE id = $1`, id)
	if err != nil {
		return false, fmt.Errorf("APIKeysRepo - Revoke: %w", err)
	}

	return tag.RowsAffected() > 0, nil
}

// TouchUsed stamps last_used_at.
func (r *APIKeysRepo) TouchUsed(ctx context.Context, id int64) error {
	if _, err := r.Pool.Exec(ctx, `UPDATE api_keys SET last_used_at = NOW() WHERE id = $1`, id); err != nil {
		return fmt.Errorf("APIKeysRepo - TouchUsed: %w", err)
	}

	return nil
}
