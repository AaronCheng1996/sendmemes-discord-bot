package v1

import (
	"net/http"
	"strings"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/controller/restapi/v1/response"
	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/repo"
	"github.com/gofiber/fiber/v2"
)

// listAuditLogs backs the dashboard's audit page: the admin_audit_logs trail,
// newest first, optionally narrowed to one action and/or target type.
func (r *V1) listAuditLogs(ctx *fiber.Ctx) error {
	offset, limit := clampPagination(parseIntQuery(ctx, "offset", 0), parseIntQuery(ctx, "limit", defaultListLimit))
	q := repo.AuditLogListQuery{
		Action:     strings.TrimSpace(ctx.Query("action")),
		TargetType: strings.TrimSpace(ctx.Query("target_type")),
	}

	items, total, err := r.a.ListAuditLogs(ctx.UserContext(), q, offset, limit)
	if err != nil {
		r.l.Error(err, "restapi - v1 - listAuditLogs")

		return errorResponse(ctx, http.StatusInternalServerError, "failed to list audit logs")
	}

	return pageJSON(ctx, items, total, offset, limit)
}

// pageJSON writes the paginated envelope, with an empty items array rather
// than null when nothing matched.
func pageJSON[T any](ctx *fiber.Ctx, items []T, total, offset, limit int) error {
	if items == nil {
		items = []T{}
	}

	return ctx.Status(http.StatusOK).JSON(response.Page[T]{
		Items:  items,
		Total:  total,
		Offset: offset,
		Limit:  limit,
	})
}

// listAuditActions backs the audit page's action filter.
func (r *V1) listAuditActions(ctx *fiber.Ctx) error {
	actions, err := r.a.ListAuditActions(ctx.UserContext())
	if err != nil {
		r.l.Error(err, "restapi - v1 - listAuditActions")

		return errorResponse(ctx, http.StatusInternalServerError, "failed to list audit actions")
	}

	if actions == nil {
		actions = []string{}
	}

	return ctx.Status(http.StatusOK).JSON(fiber.Map{"actions": actions})
}
