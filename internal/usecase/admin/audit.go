package admin

import (
	"context"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/repo"
)

// ListAuditLogs returns a page of the admin audit trail, newest first, plus the
// total matching q. Without an audit store (RecordAudit tolerates its absence,
// so this does too) the trail is simply empty.
func (uc *UseCase) ListAuditLogs(
	ctx context.Context, q repo.AuditLogListQuery, offset, limit int,
) ([]entity.AdminAuditLog, int, error) {
	if uc.audit == nil {
		return []entity.AdminAuditLog{}, 0, nil
	}

	items, err := uc.audit.List(ctx, q, offset, limit)
	if err != nil {
		return nil, 0, err
	}

	total, err := uc.audit.Count(ctx, q)
	if err != nil {
		return nil, 0, err
	}

	return items, total, nil
}

// ListAuditActions returns the distinct actions the audit trail holds, for the
// dashboard's filter. Read from the data rather than listed here, so a new
// action shows up without a release of the dashboard.
func (uc *UseCase) ListAuditActions(ctx context.Context) ([]string, error) {
	if uc.audit == nil {
		return []string{}, nil
	}

	return uc.audit.Actions(ctx)
}
