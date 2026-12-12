package v1

import (
	"errors"
	"net/http"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
	"github.com/gofiber/fiber/v2"
)

// scheduleNextRuns backs the rule editor's live schedule hint. An interval that
// does not parse is still a 200 — valid:false with the reason — because the
// editor asks on every keystroke and a half-typed cron expression is not an
// error worth a red request in the console.
func (r *V1) scheduleNextRuns(ctx *fiber.Ctx) error {
	out := r.a.PreviewSchedule(ctx.Query("interval"), parseIntQuery(ctx, "count", 0))

	return ctx.Status(http.StatusOK).JSON(out)
}

// previewRule shows what a rule will do next: when it fires and, for a
// scheduled rule, which albums its next draw could pick and how likely each is.
func (r *V1) previewRule(ctx *fiber.Ctx) error {
	id, err := parseID64Param(ctx)
	if err != nil {
		return errorResponse(ctx, http.StatusBadRequest, "invalid id")
	}

	out, err := r.a.PreviewRule(ctx.UserContext(), id, parseIntQuery(ctx, "count", 0))
	if err != nil {
		if errors.Is(err, entity.ErrRuleNotFound) {
			return errorResponse(ctx, http.StatusNotFound, "rule not found")
		}

		r.l.Error(err, "restapi - v1 - previewRule")

		return errorResponse(ctx, http.StatusInternalServerError, "failed to preview rule")
	}

	return ctx.Status(http.StatusOK).JSON(out)
}
