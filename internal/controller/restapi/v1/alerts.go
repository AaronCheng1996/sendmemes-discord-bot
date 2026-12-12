package v1

import (
	"errors"
	"net/http"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/controller/restapi/v1/request"
	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/usecase"
	"github.com/AaronCheng1996/sendmemes-discord-bot/pkg/logger"
	"github.com/gofiber/fiber/v2"
)

// Alerts holds the operator-alert routes' dependencies.
type Alerts struct {
	alerts usecase.Alerts
	a      usecase.Admin // for the audit log
	l      logger.Interface
}

// NewAlertRoutes registers the alert-settings routes on the admin group.
func NewAlertRoutes(adminGroup fiber.Router, al usecase.Alerts, a usecase.Admin, l logger.Interface) {
	r := &Alerts{alerts: al, a: a, l: l}
	adminGroup.Get("/alert-settings", r.getAlertSettings)
	adminGroup.Put("/alert-settings", r.putAlertSettings)
	adminGroup.Post("/alert-settings/test", r.testAlert)
}

func (r *Alerts) getAlertSettings(ctx *fiber.Ctx) error {
	st, err := r.alerts.Settings(ctx.UserContext())
	if err != nil {
		r.l.Error(err, "restapi - v1 - getAlertSettings")

		return errorResponse(ctx, http.StatusInternalServerError, "failed to read the alert settings")
	}

	return ctx.Status(http.StatusOK).JSON(st)
}

func (r *Alerts) putAlertSettings(ctx *fiber.Ctx) error {
	var body request.AlertSettingsPut
	if err := ctx.BodyParser(&body); err != nil {
		return errorResponse(ctx, http.StatusBadRequest, "invalid request body")
	}

	st, err := r.alerts.UpdateSettings(ctx.UserContext(), body.Enabled, body.ChannelID)
	if err != nil {
		if errors.Is(err, entity.ErrInvalidAlertChannel) {
			return errorResponse(ctx, http.StatusBadRequest, err.Error())
		}

		r.l.Error(err, "restapi - v1 - putAlertSettings")

		return errorResponse(ctx, http.StatusInternalServerError, "failed to save the alert settings")
	}

	if err = r.a.RecordAudit(ctx.UserContext(), actorFromCtx(ctx), "settings.alerts", "settings", "alerts", map[string]any{
		"enabled":    st.Enabled,
		"channel_id": st.ChannelID,
		"source":     st.Source,
	}); err != nil {
		r.l.Warn("restapi - v1 - putAlertSettings - audit: %v", err)
	}

	return ctx.Status(http.StatusOK).JSON(st)
}

// testAlert posts a test alert. Every failure is a 400 carrying the reason:
// no channel, Discord unavailable, or Discord refusing the post (a wrong
// channel id, or a channel the bot cannot write to).
func (r *Alerts) testAlert(ctx *fiber.Ctx) error {
	channelID, err := r.alerts.SendTest(ctx.UserContext())
	if err != nil {
		r.l.Warn("restapi - v1 - testAlert: %v", err)

		return errorResponse(ctx, http.StatusBadRequest, err.Error())
	}

	if err = r.a.RecordAudit(ctx.UserContext(), actorFromCtx(ctx), "settings.alerts_test", "settings", "alerts", map[string]any{
		"channel_id": channelID,
	}); err != nil {
		r.l.Warn("restapi - v1 - testAlert - audit: %v", err)
	}

	return ctx.Status(http.StatusOK).JSON(fiber.Map{"sent": true, "channel_id": channelID})
}
