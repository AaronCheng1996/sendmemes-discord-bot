package v1

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/controller/restapi/v1/request"
	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/usecase"
	"github.com/AaronCheng1996/sendmemes-discord-bot/pkg/logger"
	"github.com/gofiber/fiber/v2"
)

// defaultFeedLimit is a feed page when the client does not say.
const defaultFeedLimit = 100

// Events serves the event feeds.
type Events struct {
	ev usecase.Events
	l  logger.Interface
}

// FeedPage is one page of a feed. LatestID is the newest event overall: a
// client that got nothing, or only some types, remembers it as its next
// "after", so it never asks for the same gap twice.
type FeedPage struct {
	Items    []entity.Event `json:"items"`
	LatestID int64          `json:"latest_id"`
}

// NewEventFeedRoute registers GET /events, every type, behind guard.
func NewEventFeedRoute(v1Group fiber.Router, ev usecase.Events, guard fiber.Handler, l logger.Interface) {
	h := &Events{ev: ev, l: l}
	v1Group.Get("/events", guard, h.feed)
}

// NewViewerEventRoute registers the viewer's feed: only the types that change
// the library as the viewer shows it.
func NewViewerEventRoute(viewerGroup fiber.Router, ev usecase.Events, l logger.Interface) {
	h := &Events{ev: ev, l: l}
	viewerGroup.Get("/events", h.viewerFeed)
}

func (h *Events) feed(ctx *fiber.Ctx) error {
	var types []entity.EventType

	if raw := strings.TrimSpace(ctx.Query("types")); raw != "" {
		parsed, err := entity.ParseEventTypes(strings.Split(raw, ","))
		if err != nil {
			return errorResponse(ctx, http.StatusBadRequest, err.Error())
		}

		types = parsed
	}

	return h.page(ctx, types)
}

func (h *Events) viewerFeed(ctx *fiber.Ctx) error {
	return h.page(ctx, entity.ViewerEventTypes())
}

func (h *Events) page(ctx *fiber.Ctx, types []entity.EventType) error {
	after, err := strconv.ParseInt(ctx.Query("after", "0"), 10, 64)
	if err != nil || after < 0 {
		return errorResponse(ctx, http.StatusBadRequest, "after must be an event id")
	}

	limit := parseIntQuery(ctx, "limit", defaultFeedLimit)

	items, latest, err := h.ev.Feed(ctx.UserContext(), after, types, limit)
	if err != nil {
		h.l.Error(err, "restapi - v1 - events feed")
		return errorResponse(ctx, http.StatusInternalServerError, "failed to read events")
	}

	return ctx.Status(http.StatusOK).JSON(FeedPage{Items: items, LatestID: latest})
}

// Webhooks serves the dashboard's webhook management.
type Webhooks struct {
	hooks usecase.Webhooks
	a     usecase.Admin // for the audit log
	l     logger.Interface
}

// NewWebhookRoutes registers the webhook routes on the admin group.
func NewWebhookRoutes(adminGroup fiber.Router, hooks usecase.Webhooks, a usecase.Admin, l logger.Interface) {
	r := &Webhooks{hooks: hooks, a: a, l: l}
	adminGroup.Get("/webhooks", r.list)
	adminGroup.Post("/webhooks", r.create)
	adminGroup.Patch("/webhooks/:id", r.update)
	adminGroup.Delete("/webhooks/:id", r.remove)
	adminGroup.Post("/webhooks/:id/test", r.test)
}

func (r *Webhooks) list(ctx *fiber.Ctx) error {
	hooks, err := r.hooks.List(ctx.UserContext())
	if err != nil {
		r.l.Error(err, "restapi - v1 - listWebhooks")
		return errorResponse(ctx, http.StatusInternalServerError, "failed to list webhooks")
	}

	return ctx.Status(http.StatusOK).JSON(fiber.Map{"items": hooks, "event_types": entity.EventTypes()})
}

func (r *Webhooks) create(ctx *fiber.Ctx) error {
	var body request.WebhookWrite
	if err := ctx.BodyParser(&body); err != nil {
		return errorResponse(ctx, http.StatusBadRequest, "invalid request body")
	}

	hook, secret, err := r.hooks.Create(ctx.UserContext(), body.Input())
	if err != nil {
		return r.writeError(ctx, "createWebhook", err)
	}

	r.audit(ctx, "webhook.create", &hook)

	return ctx.Status(http.StatusCreated).JSON(fiber.Map{"webhook": hook, "secret": secret})
}

func (r *Webhooks) update(ctx *fiber.Ctx) error {
	id, err := strconv.ParseInt(ctx.Params("id"), 10, 64)
	if err != nil || id <= 0 {
		return errorResponse(ctx, http.StatusBadRequest, "invalid id")
	}

	var body request.WebhookWrite
	if err = ctx.BodyParser(&body); err != nil {
		return errorResponse(ctx, http.StatusBadRequest, "invalid request body")
	}

	hook, secret, found, err := r.hooks.Update(ctx.UserContext(), id, body.Input(), body.RotateSecret)
	if err != nil {
		return r.writeError(ctx, "updateWebhook", err)
	}

	if !found {
		return errorResponse(ctx, http.StatusNotFound, "webhook not found")
	}

	r.audit(ctx, "webhook.update", &hook)

	out := fiber.Map{"webhook": hook}
	if secret != "" {
		out["secret"] = secret
	}

	return ctx.Status(http.StatusOK).JSON(out)
}

func (r *Webhooks) remove(ctx *fiber.Ctx) error {
	id, err := strconv.ParseInt(ctx.Params("id"), 10, 64)
	if err != nil || id <= 0 {
		return errorResponse(ctx, http.StatusBadRequest, "invalid id")
	}

	found, err := r.hooks.Delete(ctx.UserContext(), id)
	if err != nil {
		r.l.Error(err, "restapi - v1 - deleteWebhook")
		return errorResponse(ctx, http.StatusInternalServerError, "failed to delete the webhook")
	}

	if !found {
		return errorResponse(ctx, http.StatusNotFound, "webhook not found")
	}

	if err = r.a.RecordAudit(ctx.UserContext(), actorFromCtx(ctx), "webhook.delete", "webhook", strconv.FormatInt(id, 10), nil); err != nil {
		r.l.Warn("restapi - v1 - deleteWebhook - audit: %v", err)
	}

	return ctx.SendStatus(http.StatusNoContent)
}

// test answers 200 with the receiver's status when it took the ping, and 502
// with the reason when it did not: the bot worked, the receiver did not.
func (r *Webhooks) test(ctx *fiber.Ctx) error {
	id, err := strconv.ParseInt(ctx.Params("id"), 10, 64)
	if err != nil || id <= 0 {
		return errorResponse(ctx, http.StatusBadRequest, "invalid id")
	}

	status, found, err := r.hooks.Test(ctx.UserContext(), id)
	if !found && err == nil {
		return errorResponse(ctx, http.StatusNotFound, "webhook not found")
	}

	if err != nil {
		return ctx.Status(http.StatusBadGateway).JSON(fiber.Map{"error": err.Error(), "status": status})
	}

	return ctx.Status(http.StatusOK).JSON(fiber.Map{"status": status})
}

func (r *Webhooks) writeError(ctx *fiber.Ctx, op string, err error) error {
	if errors.Is(err, entity.ErrInvalidWebhook) {
		return errorResponse(ctx, http.StatusBadRequest, err.Error())
	}

	r.l.Error(err, "restapi - v1 - "+op)

	return errorResponse(ctx, http.StatusInternalServerError, "failed to save the webhook")
}

func (r *Webhooks) audit(ctx *fiber.Ctx, action string, hook *entity.Webhook) {
	if err := r.a.RecordAudit(ctx.UserContext(), actorFromCtx(ctx), action, "webhook", strconv.FormatInt(hook.ID, 10), map[string]any{
		"name": hook.Name, "url": hook.URL, "event_types": hook.EventTypes, "enabled": hook.Enabled,
	}); err != nil {
		r.l.Warn("restapi - v1 - %s - audit: %v", action, err)
	}
}
