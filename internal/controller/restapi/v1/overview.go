package v1

import (
	"errors"
	"net/http"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
	"github.com/gofiber/fiber/v2"
)

// getOverview backs the dashboard's Overview page. As with the stats, a tz
// that is not an IANA zone name is a 400: "today" would otherwise be counted
// in a zone the caller did not ask for.
func (r *V1) getOverview(ctx *fiber.Ctx) error {
	out, err := r.a.GetOverview(ctx.UserContext(), ctx.Query("tz"))
	if err != nil {
		if errors.Is(err, entity.ErrInvalidTimeZone) {
			return errorResponse(ctx, http.StatusBadRequest, err.Error())
		}

		r.l.Error(err, "restapi - v1 - getOverview")

		return errorResponse(ctx, http.StatusInternalServerError, "failed to build the overview")
	}

	return ctx.Status(http.StatusOK).JSON(out)
}
