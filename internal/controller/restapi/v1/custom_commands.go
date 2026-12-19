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

// CustomCommands serves the dashboard's management of the Discord commands
// it adds.
type CustomCommands struct {
	cmds usecase.CustomCommands
	a    usecase.Admin // for the audit log
	l    logger.Interface
}

// NewCustomCommandRoutes registers the custom command routes on the admin
// group.
func NewCustomCommandRoutes(adminGroup fiber.Router, cmds usecase.CustomCommands, a usecase.Admin, l logger.Interface) {
	r := &CustomCommands{cmds: cmds, a: a, l: l}
	adminGroup.Get("/custom-commands", r.list)
	adminGroup.Post("/custom-commands", r.create)
	adminGroup.Patch("/custom-commands/:id", r.update)
	adminGroup.Delete("/custom-commands/:id", r.remove)
	adminGroup.Post("/custom-commands/:id/test", r.test)
}

func (r *CustomCommands) list(ctx *fiber.Ctx) error {
	cmds, err := r.cmds.List(ctx.UserContext())
	if err != nil {
		r.l.Error(err, "restapi - v1 - listCustomCommands")
		return errorResponse(ctx, http.StatusInternalServerError, "failed to list the commands")
	}

	return ctx.Status(http.StatusOK).JSON(fiber.Map{"items": cmds, "max": entity.MaxCustomCommands})
}

func (r *CustomCommands) create(ctx *fiber.Ctx) error {
	var body request.CustomCommandWrite
	if err := ctx.BodyParser(&body); err != nil {
		return errorResponse(ctx, http.StatusBadRequest, "invalid request body")
	}

	cmd, secret, err := r.cmds.Create(ctx.UserContext(), body.ToInput())
	if err != nil {
		return r.writeError(ctx, "createCustomCommand", err)
	}

	r.audit(ctx, "custom_command.create", &cmd)

	return ctx.Status(http.StatusCreated).JSON(fiber.Map{"command": cmd, "secret": secret})
}

func (r *CustomCommands) update(ctx *fiber.Ctx) error {
	id, err := strconv.ParseInt(ctx.Params("id"), 10, 64)
	if err != nil || id <= 0 {
		return errorResponse(ctx, http.StatusBadRequest, "invalid id")
	}

	var body request.CustomCommandWrite
	if err = ctx.BodyParser(&body); err != nil {
		return errorResponse(ctx, http.StatusBadRequest, "invalid request body")
	}

	cmd, secret, found, err := r.cmds.Update(ctx.UserContext(), id, body.ToInput(), body.RotateSecret)
	if err != nil {
		return r.writeError(ctx, "updateCustomCommand", err)
	}

	if !found {
		return errorResponse(ctx, http.StatusNotFound, "command not found")
	}

	r.audit(ctx, "custom_command.update", &cmd)

	out := fiber.Map{"command": cmd}
	if secret != "" {
		out["secret"] = secret
	}

	return ctx.Status(http.StatusOK).JSON(out)
}

func (r *CustomCommands) remove(ctx *fiber.Ctx) error {
	id, err := strconv.ParseInt(ctx.Params("id"), 10, 64)
	if err != nil || id <= 0 {
		return errorResponse(ctx, http.StatusBadRequest, "invalid id")
	}

	found, err := r.cmds.Delete(ctx.UserContext(), id)
	if err != nil {
		r.l.Error(err, "restapi - v1 - deleteCustomCommand")
		return errorResponse(ctx, http.StatusInternalServerError, "failed to delete the command")
	}

	if !found {
		return errorResponse(ctx, http.StatusNotFound, "command not found")
	}

	if err = r.a.RecordAudit(ctx.UserContext(), actorFromCtx(ctx), "custom_command.delete", "custom_command",
		strconv.FormatInt(id, 10), nil); err != nil {
		r.l.Warn("restapi - v1 - deleteCustomCommand - audit: %v", err)
	}

	return ctx.SendStatus(http.StatusNoContent)
}

// test answers 200 with what the service said, and 502 with the reason when
// it did not answer properly: the bot worked, the service did not.
func (r *CustomCommands) test(ctx *fiber.Ctx) error {
	id, err := strconv.ParseInt(ctx.Params("id"), 10, 64)
	if err != nil || id <= 0 {
		return errorResponse(ctx, http.StatusBadRequest, "invalid id")
	}

	reply, found, err := r.cmds.Test(ctx.UserContext(), id)
	if !found && err == nil {
		return errorResponse(ctx, http.StatusNotFound, "command not found")
	}

	if err != nil {
		return ctx.Status(http.StatusBadGateway).JSON(fiber.Map{"error": err.Error(), "status": reply.Status})
	}

	return ctx.Status(http.StatusOK).JSON(reply)
}

func (r *CustomCommands) writeError(ctx *fiber.Ctx, op string, err error) error {
	if errors.Is(err, entity.ErrInvalidCustomCommand) {
		return errorResponse(ctx, http.StatusBadRequest, err.Error())
	}

	r.l.Error(err, "restapi - v1 - "+op)

	return errorResponse(ctx, http.StatusInternalServerError, "failed to save the command")
}

func (r *CustomCommands) audit(ctx *fiber.Ctx, action string, cmd *entity.CustomCommand) {
	if err := r.a.RecordAudit(ctx.UserContext(), actorFromCtx(ctx), action, "custom_command", strconv.FormatInt(cmd.ID, 10), map[string]any{
		"name": cmd.Name, "url": cmd.URL, "manage": cmd.Manage, "enabled": cmd.Enabled,
	}); err != nil {
		r.l.Warn("restapi - v1 - %s - audit: %v", action, err)
	}
}
