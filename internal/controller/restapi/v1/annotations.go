package v1

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/usecase"
	"github.com/AaronCheng1996/sendmemes-discord-bot/pkg/logger"
	"github.com/gofiber/fiber/v2"
)

// Annotations serves annotation workers, and what they found to the
// dashboard and the viewer. Each group of routes sits behind its own
// credential.
type Annotations struct {
	a usecase.Annotations
	l logger.Interface
}

// NewAnnotationIngestRoutes registers a worker's routes, each behind guard:
// what to do, the file itself, and where to put the result.
func NewAnnotationIngestRoutes(v1Group fiber.Router, a usecase.Annotations, guard fiber.Handler, l logger.Interface) {
	h := &Annotations{a: a, l: l}
	// Before /:kind/pending, which would otherwise take "media" for a kind.
	v1Group.Get("/annotations/media/:id", guard, h.media)
	v1Group.Get("/annotations/:kind/pending", guard, h.pending)
	v1Group.Put("/annotations/:kind/:id", guard, h.save)
}

// NewAnnotationAdminRoutes registers the dashboard's routes.
func NewAnnotationAdminRoutes(adminGroup fiber.Router, a usecase.Annotations, l logger.Interface) {
	h := &Annotations{a: a, l: l}
	adminGroup.Get("/annotations", h.kinds)
	adminGroup.Post("/annotations/:kind/reset", h.reset)
	adminGroup.Get("/images/:id/annotations", h.forImage)
}

// NewAnnotationViewerRoutes registers the viewer's read of an album's
// annotations behind the viewer key.
func NewAnnotationViewerRoutes(viewerGroup fiber.Router, a usecase.Annotations, l logger.Interface) {
	h := &Annotations{a: a, l: l}
	viewerGroup.Get("/albums/:id/annotations", h.forAlbum)
}

type annotationPut struct {
	Status string          `json:"status"`
	Data   json.RawMessage `json:"data"`
	Text   string          `json:"text"`
	Worker string          `json:"worker"`
	Error  string          `json:"error"`
}

func (h *Annotations) fail(ctx *fiber.Ctx, err error, op string) error {
	switch {
	case errors.Is(err, entity.ErrAnnotationNotFound):
		return errorResponse(ctx, http.StatusNotFound, "file not found")
	case errors.Is(err, entity.ErrInvalidAnnotation):
		return errorResponse(ctx, http.StatusBadRequest, err.Error())
	}

	h.l.Error(err, "restapi - v1 - annotations "+op)

	return errorResponse(ctx, http.StatusInternalServerError, "request failed")
}

// pending lists the next files for a worker of :kind.
func (h *Annotations) pending(ctx *fiber.Ctx) error {
	items, total, err := h.a.Pending(ctx.UserContext(), ctx.Params("kind"), ctx.Query("media"),
		parseIntQuery(ctx, "limit", defaultPendingBatch))
	if err != nil {
		return h.fail(ctx, err, "pending")
	}

	return ctx.JSON(fiber.Map{"items": items, "remaining": total})
}

// media streams one file's original to a worker.
func (h *Annotations) media(ctx *fiber.Ctx) error {
	id, err := parseIDParam(ctx)
	if err != nil {
		return ctx.SendStatus(http.StatusNotFound)
	}

	stream, err := h.a.OpenMedia(ctx.UserContext(), id)
	switch {
	case errors.Is(err, entity.ErrAnnotationNotFound):
		return ctx.SendStatus(http.StatusNotFound)
	case err != nil:
		h.l.Error(err, "restapi - v1 - annotations media")

		return ctx.SendStatus(http.StatusBadGateway)
	}

	ctx.Set(fiber.HeaderContentType, stream.ContentType)
	// fasthttp closes the body once it has been written out.
	return ctx.SendStream(stream.Body, int(stream.ContentLength))
}

// save stores a worker's result for one file.
func (h *Annotations) save(ctx *fiber.Ctx) error {
	id, err := parseIDParam(ctx)
	if err != nil {
		return errorResponse(ctx, http.StatusBadRequest, "invalid id")
	}

	var body annotationPut
	if err = json.Unmarshal(ctx.Body(), &body); err != nil {
		return errorResponse(ctx, http.StatusBadRequest, "invalid request body")
	}

	a := &entity.Annotation{
		Kind: ctx.Params("kind"), Status: body.Status, Data: body.Data, Text: body.Text, Worker: body.Worker, Error: body.Error,
	}
	if err = h.a.Save(ctx.UserContext(), id, a); err != nil {
		return h.fail(ctx, err, "save")
	}

	return ctx.JSON(a)
}

func (h *Annotations) kinds(ctx *fiber.Ctx) error {
	out, err := h.a.Kinds(ctx.UserContext())
	if err != nil {
		return h.fail(ctx, err, "kinds")
	}

	return ctx.JSON(fiber.Map{"items": out, "max_attempts": entity.AnnotationMaxAttempts})
}

func (h *Annotations) reset(ctx *fiber.Ctx) error {
	var body struct {
		// Scope is "failed" (the default) or "all".
		Scope string `json:"scope"`
	}
	if len(ctx.Body()) > 0 {
		if err := json.Unmarshal(ctx.Body(), &body); err != nil {
			return errorResponse(ctx, http.StatusBadRequest, "invalid request body")
		}
	}

	if body.Scope != "" && body.Scope != "failed" && body.Scope != "all" {
		return errorResponse(ctx, http.StatusBadRequest, "scope must be failed or all")
	}

	n, err := h.a.Reset(ctx.UserContext(), actorFromCtx(ctx), ctx.Params("kind"), body.Scope != "all")
	if err != nil {
		return h.fail(ctx, err, "reset")
	}

	return ctx.JSON(fiber.Map{"reset": n})
}

func (h *Annotations) forImage(ctx *fiber.Ctx) error {
	id, err := parseIDParam(ctx)
	if err != nil {
		return errorResponse(ctx, http.StatusBadRequest, "invalid id")
	}

	out, err := h.a.ForImage(ctx.UserContext(), id)
	if err != nil {
		return h.fail(ctx, err, "for image")
	}

	return ctx.JSON(out)
}

// forAlbum lists an album's done annotations, of ?kind= or every kind.
func (h *Annotations) forAlbum(ctx *fiber.Ctx) error {
	id, err := parseIDParam(ctx)
	if err != nil {
		return errorResponse(ctx, http.StatusBadRequest, "invalid id")
	}

	out, err := h.a.ForAlbum(ctx.UserContext(), id, ctx.Query("kind"))
	if err != nil {
		return h.fail(ctx, err, "for album")
	}

	items := make([]fiber.Map, 0, len(out))
	for i := range out {
		items = append(items, fiber.Map{"image_id": out[i].ImageID, "kind": out[i].Kind, "data": out[i].Data, "text": out[i].Text})
	}

	return ctx.JSON(fiber.Map{"items": items})
}
