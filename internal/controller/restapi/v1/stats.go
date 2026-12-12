package v1

import (
	"errors"
	"net/http"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
	"github.com/gofiber/fiber/v2"
)

// getStats backs the dashboard's Stats page. days is clamped to 1-365; a tz
// that is not an IANA zone name is the one input worth a 400, since the
// series would otherwise be bucketed in a zone the caller did not ask for.
func (r *V1) getStats(ctx *fiber.Ctx) error {
	out, err := r.a.GetStats(ctx.UserContext(), parseIntQuery(ctx, "days", 0), ctx.Query("tz"))
	if err != nil {
		if errors.Is(err, entity.ErrInvalidTimeZone) {
			return errorResponse(ctx, http.StatusBadRequest, err.Error())
		}

		r.l.Error(err, "restapi - v1 - getStats")

		return errorResponse(ctx, http.StatusInternalServerError, "failed to build stats")
	}

	return ctx.Status(http.StatusOK).JSON(out)
}
