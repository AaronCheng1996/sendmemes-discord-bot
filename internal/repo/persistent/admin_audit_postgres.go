package persistent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/repo"
	"github.com/AaronCheng1996/sendmemes-discord-bot/pkg/postgres"
	sq "github.com/Masterminds/squirrel"
	"github.com/jackc/pgx/v5"
)

// AdminAuditRepo persists admin audit events.
type AdminAuditRepo struct {
	*postgres.Postgres
}

// NewAdminAuditRepo creates a new admin audit repository.
func NewAdminAuditRepo(pg *postgres.Postgres) *AdminAuditRepo {
	return &AdminAuditRepo{Postgres: pg}
}

// Insert stores one audit row. Nil metadata is stored as an empty object, not
// JSON null, so every row reads back with the same shape.
func (r *AdminAuditRepo) Insert(ctx context.Context, log entity.AdminAuditLog) error {
	metadata := log.Metadata
	if metadata == nil {
		metadata = map[string]any{}
	}

	meta, err := json.Marshal(metadata)
	if err != nil {
		return fmt.Errorf("AdminAuditRepo - Insert - json.Marshal: %w", err)
	}

	sql, args, err := r.Builder.
		Insert("admin_audit_logs").
		Columns("actor", "action", "target_type", "target_id", "metadata").
		Values(log.Actor, log.Action, log.TargetType, log.TargetID, meta).
		ToSql()
	if err != nil {
		return fmt.Errorf("AdminAuditRepo - Insert - r.Builder: %w", err)
	}
	if _, err = r.Pool.Exec(ctx, sql, args...); err != nil {
		return fmt.Errorf("AdminAuditRepo - Insert - Exec: %w", err)
	}
	return nil
}

// applyAuditLogFilters narrows a listing to one action and/or target type.
func applyAuditLogFilters(b sq.SelectBuilder, q repo.AuditLogListQuery) sq.SelectBuilder {
	if action := strings.TrimSpace(q.Action); action != "" {
		b = b.Where(sq.Eq{"action": action})
	}

	if targetType := strings.TrimSpace(q.TargetType); targetType != "" {
		b = b.Where(sq.Eq{"target_type": targetType})
	}

	return b
}

// List returns entries newest first with offset/limit pagination.
func (r *AdminAuditRepo) List(ctx context.Context, q repo.AuditLogListQuery, offset, limit int) ([]entity.AdminAuditLog, error) {
	if limit <= 0 {
		return []entity.AdminAuditLog{}, nil
	}

	sql, args, err := applyAuditLogFilters(r.Builder.
		Select("id", "actor", "action", "target_type", "target_id", "metadata", "created_at").
		From("admin_audit_logs"), q).
		OrderBy("created_at DESC", "id DESC").
		Suffix("LIMIT ? OFFSET ?", limit, max(offset, 0)).
		ToSql()
	if err != nil {
		return nil, fmt.Errorf("AdminAuditRepo - List - r.Builder: %w", err)
	}

	rows, err := r.Pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("AdminAuditRepo - List - Query: %w", err)
	}
	defer rows.Close()

	logs := make([]entity.AdminAuditLog, 0, limit)

	for rows.Next() {
		log, scanErr := scanAuditLog(rows)
		if scanErr != nil {
			return nil, fmt.Errorf("AdminAuditRepo - List - Scan: %w", scanErr)
		}

		logs = append(logs, log)
	}

	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("AdminAuditRepo - List - rows.Err: %w", err)
	}

	return logs, nil
}

// scanAuditLog reads one row of List's projection.
func scanAuditLog(rows pgx.Rows) (entity.AdminAuditLog, error) {
	var (
		log entity.AdminAuditLog
		raw []byte
	)

	err := rows.Scan(&log.ID, &log.Actor, &log.Action, &log.TargetType, &log.TargetID, &raw, &log.CreatedAt)
	if err != nil {
		return entity.AdminAuditLog{}, err
	}

	if log.Metadata, err = decodeAuditMetadata(raw); err != nil {
		return entity.AdminAuditLog{}, fmt.Errorf("metadata of entry %d: %w", log.ID, err)
	}

	return log, nil
}

// decodeAuditMetadata reads stored metadata as an object. Entries written
// before Insert normalised nil hold JSON null, which reads back as an empty
// object; the column does not constrain the JSON type, so any other non-object
// value is kept under "value" rather than dropped.
func decodeAuditMetadata(raw []byte) (map[string]any, error) {
	var v any
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &v); err != nil {
			return nil, err
		}
	}

	switch m := v.(type) {
	case nil:
		return map[string]any{}, nil
	case map[string]any:
		return m, nil
	default:
		return map[string]any{"value": m}, nil
	}
}

// Count returns how many entries match the listing filters.
func (r *AdminAuditRepo) Count(ctx context.Context, q repo.AuditLogListQuery) (int, error) {
	sql, args, err := applyAuditLogFilters(r.Builder.Select("COUNT(*)").From("admin_audit_logs"), q).ToSql()
	if err != nil {
		return 0, fmt.Errorf("AdminAuditRepo - Count - r.Builder: %w", err)
	}

	var n int
	if err = r.Pool.QueryRow(ctx, sql, args...).Scan(&n); err != nil {
		return 0, fmt.Errorf("AdminAuditRepo - Count - QueryRow: %w", err)
	}

	return n, nil
}

// Actions returns the distinct actions recorded so far, sorted.
func (r *AdminAuditRepo) Actions(ctx context.Context) ([]string, error) {
	sql, args, err := r.Builder.
		Select("DISTINCT action").
		From("admin_audit_logs").
		OrderBy("action ASC").
		ToSql()
	if err != nil {
		return nil, fmt.Errorf("AdminAuditRepo - Actions - r.Builder: %w", err)
	}

	rows, err := r.Pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("AdminAuditRepo - Actions - Query: %w", err)
	}

	actions, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, fmt.Errorf("AdminAuditRepo - Actions - CollectRows: %w", err)
	}

	return actions, nil
}
