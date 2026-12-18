package v1

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/controller/restapi/v1/request"
	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/usecase"
	"github.com/AaronCheng1996/sendmemes-discord-bot/pkg/logger"
	"github.com/gofiber/fiber/v2"
)

// APIKeys serves the dashboard's management of per-client API keys.
type APIKeys struct {
	keys usecase.APIKeys
	a    usecase.Admin // for the audit log
	l    logger.Interface
}

// NewAPIKeyRoutes registers the API key routes on the admin group.
func NewAPIKeyRoutes(adminGroup fiber.Router, keys usecase.APIKeys, a usecase.Admin, l logger.Interface) {
	r := &APIKeys{keys: keys, a: a, l: l}
	adminGroup.Get("/api-keys", r.list)
	adminGroup.Post("/api-keys", r.create)
	adminGroup.Delete("/api-keys/:id", r.revoke)
}

func (r *APIKeys) list(ctx *fiber.Ctx) error {
	keys, err := r.keys.List(ctx.UserContext())
	if err != nil {
		r.l.Error(err, "restapi - v1 - listAPIKeys")
		return errorResponse(ctx, http.StatusInternalServerError, "failed to list api keys")
	}

	return ctx.Status(http.StatusOK).JSON(fiber.Map{"items": keys, "scopes": entity.APIScopes()})
}

// create answers with the secret, the one time it leaves the server.
func (r *APIKeys) create(ctx *fiber.Ctx) error {
	var body request.APIKeyCreate
	if err := ctx.BodyParser(&body); err != nil {
		return errorResponse(ctx, http.StatusBadRequest, "invalid request body")
	}

	actor := actorFromCtx(ctx)

	key, secret, err := r.keys.Create(ctx.UserContext(), body.Name, body.Scopes, actor)
	if err != nil {
		if errors.Is(err, entity.ErrInvalidAPIKey) {
			return errorResponse(ctx, http.StatusBadRequest, err.Error())
		}

		r.l.Error(err, "restapi - v1 - createAPIKey")

		return errorResponse(ctx, http.StatusInternalServerError, "failed to create the api key")
	}

	if err = r.a.RecordAudit(ctx.UserContext(), actor, "api_key.create", "api_key", strconv.FormatInt(key.ID, 10), map[string]any{
		"name": key.Name, "prefix": key.Prefix, "scopes": key.Scopes,
	}); err != nil {
		r.l.Warn("restapi - v1 - createAPIKey - audit: %v", err)
	}

	return ctx.Status(http.StatusCreated).JSON(fiber.Map{"key": key, "secret": secret})
}

func (r *APIKeys) revoke(ctx *fiber.Ctx) error {
	id, err := strconv.ParseInt(ctx.Params("id"), 10, 64)
	if err != nil || id <= 0 {
		return errorResponse(ctx, http.StatusBadRequest, "invalid id")
	}

	found, err := r.keys.Revoke(ctx.UserContext(), id)
	if err != nil {
		r.l.Error(err, "restapi - v1 - revokeAPIKey")
		return errorResponse(ctx, http.StatusInternalServerError, "failed to revoke the api key")
	}

	if !found {
		return errorResponse(ctx, http.StatusNotFound, "api key not found")
	}

	if err = r.a.RecordAudit(ctx.UserContext(), actorFromCtx(ctx), "api_key.revoke", "api_key", strconv.FormatInt(id, 10), nil); err != nil {
		r.l.Warn("restapi - v1 - revokeAPIKey - audit: %v", err)
	}

	return ctx.SendStatus(http.StatusNoContent)
}
