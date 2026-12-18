package v1

import (
	"errors"
	"net/http"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/controller/restapi/v1/response"
	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/usecase"
	"github.com/AaronCheng1996/sendmemes-discord-bot/pkg/logger"
	"github.com/gofiber/fiber/v2"
)

// ImageText serves the text read off pictures: to the OCR sidecar that reads
// it, the dashboard that manages it, and the viewer that searches it. Each
// group of routes is mounted behind its own credential.
type ImageText struct {
	t usecase.ImageText
	l logger.Interface
}

const defaultPendingBatch = 100

// NewImageTextIngestRoutes registers the reader's routes, each behind guard:
// what to read, the picture itself, and where to put the result.
func NewImageTextIngestRoutes(v1Group fiber.Router, t usecase.ImageText, guard fiber.Handler, l logger.Interface) {
	h := &ImageText{t: t, l: l}
	v1Group.Get("/image-text/pending", guard, h.pending)
	v1Group.Get("/image-text/media/:id", guard, h.media)
	v1Group.Put("/image-text/:id", guard, h.save)
}

// NewImageTextAdminRoutes registers the dashboard's routes.
func NewImageTextAdminRoutes(adminGroup fiber.Router, t usecase.ImageText, l logger.Interface) {
	h := &ImageText{t: t, l: l}
	adminGroup.Get("/image-text/status", h.status)
	adminGroup.Post("/image-text/reset", h.reset)
	adminGroup.Get("/images/:id/text", h.get)
	adminGroup.Patch("/images/:id/text", h.correct)
}

// NewImageTextViewerRoutes registers the viewer's search behind the viewer key.
func NewImageTextViewerRoutes(viewerGroup fiber.Router, t usecase.ImageText, l logger.Interface) {
	h := &ImageText{t: t, l: l}
	viewerGroup.Get("/search", h.search)
}

type imageTextPut struct {
	Status   string `json:"status"`
	Text     string `json:"text"`
	TextHant string `json:"text_hant"`
	Engine   string `json:"engine"`
	Error    string `json:"error"`
}

type imageTextPatch struct {
	Text *string `json:"text"`
}

type imageTextReset struct {
	// Scope is "failed" (the default) or "all". It is ignored when ImageIDs
	// names the pictures.
	Scope string `json:"scope"`
	// ImageIDs, when set, has just these pictures read again.
	ImageIDs []int `json:"image_ids"`
}

func (h *ImageText) fail(ctx *fiber.Ctx, err error, op string) error {
	switch {
	case errors.Is(err, entity.ErrImageTextNotFound):
		return errorResponse(ctx, http.StatusNotFound, "image not found")
	case errors.Is(err, entity.ErrInvalidImageText):
		return errorResponse(ctx, http.StatusBadRequest, err.Error())
	}

	h.l.Error(err, "restapi - v1 - image text "+op)

	return errorResponse(ctx, http.StatusInternalServerError, "request failed")
}

// pending lists the next pictures to read.
func (h *ImageText) pending(ctx *fiber.Ctx) error {
	items, total, err := h.t.Pending(ctx.UserContext(), parseIntQuery(ctx, "limit", defaultPendingBatch))
	if err != nil {
		return h.fail(ctx, err, "pending")
	}

	return ctx.JSON(fiber.Map{"items": items, "remaining": total})
}

// media streams one picture's original to the reader.
func (h *ImageText) media(ctx *fiber.Ctx) error {
	id, err := parseIDParam(ctx)
	if err != nil {
		return ctx.SendStatus(http.StatusNotFound)
	}

	stream, err := h.t.OpenMedia(ctx.UserContext(), id)
	switch {
	case errors.Is(err, entity.ErrImageTextNotFound):
		return ctx.SendStatus(http.StatusNotFound)
	case err != nil:
		h.l.Error(err, "restapi - v1 - image text media")

		return ctx.SendStatus(http.StatusBadGateway)
	}

	ctx.Set(fiber.HeaderContentType, stream.ContentType)
	// fasthttp closes the body once it has been written out.
	return ctx.SendStream(stream.Body, int(stream.ContentLength))
}

// save stores the reader's result for one picture.
func (h *ImageText) save(ctx *fiber.Ctx) error {
	id, err := parseIDParam(ctx)
	if err != nil {
		return errorResponse(ctx, http.StatusBadRequest, "invalid id")
	}

	var body imageTextPut
	if err = ctx.BodyParser(&body); err != nil {
		return errorResponse(ctx, http.StatusBadRequest, "invalid request body")
	}

	saved, err := h.t.Save(ctx.UserContext(), id, &entity.ImageText{
		Status: body.Status, Text: body.Text, TextHant: body.TextHant, Engine: body.Engine, Error: body.Error,
	})
	if err != nil {
		return h.fail(ctx, err, "save")
	}

	return ctx.JSON(fiber.Map{"saved": saved})
}

func (h *ImageText) status(ctx *fiber.Ctx) error {
	out, err := h.t.Status(ctx.UserContext())
	if err != nil {
		return h.fail(ctx, err, "status")
	}

	return ctx.JSON(out)
}

func (h *ImageText) reset(ctx *fiber.Ctx) error {
	var body imageTextReset
	if len(ctx.Body()) > 0 {
		if err := ctx.BodyParser(&body); err != nil {
			return errorResponse(ctx, http.StatusBadRequest, "invalid request body")
		}
	}

	if len(body.ImageIDs) > 0 {
		n, err := h.t.ResetImages(ctx.UserContext(), actorFromCtx(ctx), body.ImageIDs)
		if err != nil {
			return h.fail(ctx, err, "reset")
		}

		return ctx.JSON(fiber.Map{"reset": n})
	}

	var failedOnly bool

	switch body.Scope {
	case "", "failed":
		failedOnly = true
	case "all":
	default:
		return errorResponse(ctx, http.StatusBadRequest, `scope must be "failed" or "all"`)
	}

	n, err := h.t.Reset(ctx.UserContext(), actorFromCtx(ctx), failedOnly)
	if err != nil {
		return h.fail(ctx, err, "reset")
	}

	return ctx.JSON(fiber.Map{"reset": n})
}

func (h *ImageText) get(ctx *fiber.Ctx) error {
	id, err := parseIDParam(ctx)
	if err != nil {
		return errorResponse(ctx, http.StatusBadRequest, "invalid id")
	}

	out, err := h.t.Get(ctx.UserContext(), id)
	if err != nil {
		return h.fail(ctx, err, "get")
	}

	return ctx.JSON(out)
}

func (h *ImageText) correct(ctx *fiber.Ctx) error {
	id, err := parseIDParam(ctx)
	if err != nil {
		return errorResponse(ctx, http.StatusBadRequest, "invalid id")
	}

	var body imageTextPatch
	if err = ctx.BodyParser(&body); err != nil || body.Text == nil {
		return errorResponse(ctx, http.StatusBadRequest, "text is required")
	}

	out, err := h.t.Correct(ctx.UserContext(), actorFromCtx(ctx), id, *body.Text)
	if err != nil {
		return h.fail(ctx, err, "correct")
	}

	return ctx.JSON(out)
}

// search finds pictures by the words in them, for the viewer.
func (h *ImageText) search(ctx *fiber.Ctx) error {
	offset, limit := clampPagination(parseIntQuery(ctx, "offset", 0), parseIntQuery(ctx, "limit", defaultListLimit))

	items, total, err := h.t.Search(ctx.UserContext(), ctx.Query("q"), offset, limit)
	if err != nil {
		return h.fail(ctx, err, "search")
	}

	return ctx.JSON(response.Page[entity.ImageTextHit]{Items: items, Total: total, Offset: offset, Limit: limit})
}
