package v1

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/controller/restapi/v1/request"
	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/controller/restapi/v1/response"
	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/repo"
	"github.com/gofiber/fiber/v2"
)

const (
	defaultListLimit = 50
	maxListLimit     = 200
)

// clampPagination normalises offset/limit so callers cannot abuse the API.
func clampPagination(offset, limit int) (int, int) {
	if offset < 0 {
		offset = 0
	}
	if limit <= 0 {
		limit = defaultListLimit
	}
	if limit > maxListLimit {
		limit = maxListLimit
	}
	return offset, limit
}

func actorFromCtx(ctx *fiber.Ctx) string {
	actor := strings.TrimSpace(ctx.Get("X-Admin-Actor"))
	if actor == "" {
		return "api_key"
	}
	return actor
}

func parseIntQuery(ctx *fiber.Ctx, key string, defaultVal int) int {
	v := strings.TrimSpace(ctx.Query(key))
	if v == "" {
		return defaultVal
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return defaultVal
	}
	return n
}

// parseBoolQuery reads an opt-in flag. Anything but a recognized "true" spelling
// is false, so a malformed value keeps the safe default rather than erroring.
func parseBoolQuery(ctx *fiber.Ctx, key string) bool {
	switch strings.ToLower(strings.TrimSpace(ctx.Query(key))) {
	case "1", "true", "yes":
		return true
	default:
		return false
	}
}

func parseIDParam(ctx *fiber.Ctx) (int, error) {
	return strconv.Atoi(strings.TrimSpace(ctx.Params("id")))
}

func parseID64Param(ctx *fiber.Ctx) (int64, error) {
	return strconv.ParseInt(strings.TrimSpace(ctx.Params("id")), 10, 64)
}

func parseAlbumListQuery(ctx *fiber.Ctx) repo.AlbumAdminListQuery {
	q := repo.AlbumAdminListQuery{
		SortBy:         strings.TrimSpace(ctx.Query("sort_by")),
		FilterCol:      strings.TrimSpace(ctx.Query("filter_field")),
		FilterQ:        strings.TrimSpace(ctx.Query("filter_q")),
		IncludeMissing: parseBoolQuery(ctx, "include_missing"),
	}
	so := strings.ToLower(strings.TrimSpace(ctx.Query("sort_order")))
	q.SortAsc = so == "" || so == "asc"
	if q.SortBy == "" {
		q.SortBy = "id"
	}
	return q
}

func parseImageListQuery(ctx *fiber.Ctx) repo.ImageAdminListQuery {
	q := repo.ImageAdminListQuery{
		AlbumScopeID:   parseIntQuery(ctx, "album_id", 0),
		SortBy:         strings.TrimSpace(ctx.Query("sort_by")),
		FilterCol:      strings.TrimSpace(ctx.Query("filter_field")),
		FilterQ:        strings.TrimSpace(ctx.Query("filter_q")),
		IncludeDeleted: parseBoolQuery(ctx, "include_deleted"),
	}
	so := strings.ToLower(strings.TrimSpace(ctx.Query("sort_order")))
	q.SortAsc = so == "" || so == "asc"
	if q.SortBy == "" {
		q.SortBy = "id"
	}
	return q
}

func (r *V1) listAlbums(ctx *fiber.Ctx) error {
	offset, limit := clampPagination(parseIntQuery(ctx, "offset", 0), parseIntQuery(ctx, "limit", defaultListLimit))
	albums, total, err := r.a.ListAlbums(ctx.UserContext(), parseAlbumListQuery(ctx), offset, limit)
	if err != nil {
		r.l.Error(err, "restapi - v1 - listAlbums")
		return errorResponse(ctx, http.StatusInternalServerError, "failed to list albums")
	}
	if albums == nil {
		albums = []entity.Album{}
	}
	return ctx.Status(http.StatusOK).JSON(response.Page[entity.Album]{
		Items:  albums,
		Total:  total,
		Offset: offset,
		Limit:  limit,
	})
}

func (r *V1) createAlbum(ctx *fiber.Ctx) error {
	var body request.AlbumCreate
	if err := ctx.BodyParser(&body); err != nil {
		return errorResponse(ctx, http.StatusBadRequest, "invalid request body")
	}
	if err := r.v.Struct(body); err != nil {
		return errorResponse(ctx, http.StatusBadRequest, "invalid request body")
	}
	album, err := r.a.CreateAlbum(ctx.UserContext(), body.Edit())
	if err != nil {
		r.l.Error(err, "restapi - v1 - createAlbum")
		return errorResponse(ctx, http.StatusBadRequest, err.Error())
	}
	_ = r.a.RecordAudit(ctx.UserContext(), actorFromCtx(ctx), "album.create", "album", strconv.Itoa(album.ID), map[string]any{
		"name":             album.Name,
		"send_mode":        album.SendMode,
		"send_config_json": album.SendConfigJSON,
		"display":          album.Display,
		"attributes":       album.Attributes,
	})
	return ctx.Status(http.StatusCreated).JSON(album)
}

func (r *V1) getAlbum(ctx *fiber.Ctx) error {
	id, err := parseIDParam(ctx)
	if err != nil {
		return errorResponse(ctx, http.StatusBadRequest, "invalid id")
	}
	album, err := r.a.GetAlbum(ctx.UserContext(), id)
	if err != nil {
		r.l.Error(err, "restapi - v1 - getAlbum")
		return errorResponse(ctx, http.StatusNotFound, "album not found")
	}
	return ctx.Status(http.StatusOK).JSON(album)
}

func (r *V1) updateAlbum(ctx *fiber.Ctx) error {
	id, err := parseIDParam(ctx)
	if err != nil {
		return errorResponse(ctx, http.StatusBadRequest, "invalid id")
	}
	var body request.AlbumUpdate
	if err = ctx.BodyParser(&body); err != nil {
		return errorResponse(ctx, http.StatusBadRequest, "invalid request body")
	}
	if err = r.v.Struct(body); err != nil {
		return errorResponse(ctx, http.StatusBadRequest, "invalid request body")
	}
	album, err := r.a.UpdateAlbum(ctx.UserContext(), id, body.Edit())
	if err != nil {
		r.l.Error(err, "restapi - v1 - updateAlbum")
		return errorResponse(ctx, http.StatusBadRequest, err.Error())
	}
	meta := map[string]any{
		"name":             body.Name,
		"send_mode":        body.SendMode,
		"send_config_json": body.SendConfigJSON,
	}
	if body.Display != nil {
		meta["display"] = album.Display
	}
	if body.Attributes != nil {
		meta["attributes"] = album.Attributes
	}
	_ = r.a.RecordAudit(ctx.UserContext(), actorFromCtx(ctx), "album.update", "album", strconv.Itoa(id), meta)
	return ctx.Status(http.StatusOK).JSON(album)
}

// updateAlbums applies one change to many albums: the Albums page's batch edit.
// It is a single audit entry, not one per album, so a batch reads as the one
// action it was.
func (r *V1) updateAlbums(ctx *fiber.Ctx) error {
	var body request.AlbumBatchUpdate
	if err := ctx.BodyParser(&body); err != nil {
		return errorResponse(ctx, http.StatusBadRequest, "invalid request body")
	}

	if err := r.v.Struct(body); err != nil {
		return errorResponse(ctx, http.StatusBadRequest, "ids must list 1 to 500 albums")
	}

	change := entity.AlbumBatchChange{
		SendMode:   entity.AlbumSendMode(strings.TrimSpace(body.SendMode)),
		Config:     body.Config,
		Attributes: body.Attributes,
	}
	if body.Display != nil {
		d := entity.AlbumDisplay(*body.Display)
		change.Display = &d
	}

	albums, err := r.a.UpdateAlbums(ctx.UserContext(), body.IDs, change)

	// A write that fails part way has still changed the albums before it, so
	// those are audited either way.
	if len(albums) > 0 {
		r.auditAlbumBatch(ctx, albums, body)
	}

	if err != nil {
		r.l.Error(err, "restapi - v1 - updateAlbums")

		status := http.StatusInternalServerError
		if errors.Is(err, entity.ErrInvalidAlbumBatch) || errors.Is(err, entity.ErrInvalidSendConfigPatch) {
			status = http.StatusBadRequest
		}

		return errorResponse(ctx, status, err.Error())
	}

	return ctx.Status(http.StatusOK).JSON(fiber.Map{"updated": len(albums), "albums": albums})
}

// auditAlbumBatch records a batch edit as one entry naming every album it
// saved.
func (r *V1) auditAlbumBatch(ctx *fiber.Ctx, albums []entity.Album, body request.AlbumBatchUpdate) {
	ids := make([]string, 0, len(albums))
	savedIDs := make([]int, 0, len(albums))

	for i := range albums {
		ids = append(ids, strconv.Itoa(albums[i].ID))
		savedIDs = append(savedIDs, albums[i].ID)
	}

	meta := map[string]any{"ids": savedIDs, "count": len(albums)}
	if body.SendMode != "" {
		meta["send_mode"] = body.SendMode
	}

	if len(body.Config) > 0 {
		meta["config"] = body.Config
	}

	if body.Display != nil {
		meta["display"] = *body.Display
	}

	if len(body.Attributes) > 0 {
		meta["attributes"] = body.Attributes
	}

	err := r.a.RecordAudit(ctx.UserContext(), actorFromCtx(ctx), "album.batch_update", "album", strings.Join(ids, ","), meta)
	if err != nil {
		r.l.Error(err, "restapi - v1 - updateAlbums - audit")
	}
}

func (r *V1) deleteAlbum(ctx *fiber.Ctx) error {
	id, err := parseIDParam(ctx)
	if err != nil {
		return errorResponse(ctx, http.StatusBadRequest, "invalid id")
	}
	if err = r.a.DeleteAlbum(ctx.UserContext(), id); err != nil {
		r.l.Error(err, "restapi - v1 - deleteAlbum")
		return errorResponse(ctx, http.StatusBadRequest, "failed to delete album")
	}
	_ = r.a.RecordAudit(ctx.UserContext(), actorFromCtx(ctx), "album.delete", "album", strconv.Itoa(id), nil)
	return ctx.SendStatus(http.StatusNoContent)
}

func (r *V1) listImages(ctx *fiber.Ctx) error {
	offset, limit := clampPagination(parseIntQuery(ctx, "offset", 0), parseIntQuery(ctx, "limit", defaultListLimit))
	images, total, err := r.a.ListImages(ctx.UserContext(), parseImageListQuery(ctx), offset, limit)
	if err != nil {
		r.l.Error(err, "restapi - v1 - listImages")
		return errorResponse(ctx, http.StatusInternalServerError, "failed to list images")
	}
	if images == nil {
		images = []entity.Image{}
	}
	return ctx.Status(http.StatusOK).JSON(response.Page[entity.Image]{
		Items:  images,
		Total:  total,
		Offset: offset,
		Limit:  limit,
	})
}

func (r *V1) createImage(ctx *fiber.Ctx) error {
	var body request.ImageCreate
	if err := ctx.BodyParser(&body); err != nil {
		return errorResponse(ctx, http.StatusBadRequest, "invalid request body")
	}
	if err := r.v.Struct(body); err != nil {
		return errorResponse(ctx, http.StatusBadRequest, "invalid request body")
	}
	img, err := r.a.CreateImage(ctx.UserContext(), entity.Image{
		URL:     body.URL,
		Source:  body.Source,
		GuildID: body.GuildID,
		AlbumID: body.AlbumID,
		FileID:  body.FileID,
	})
	if err != nil {
		r.l.Error(err, "restapi - v1 - createImage")
		return errorResponse(ctx, http.StatusBadRequest, err.Error())
	}
	_ = r.a.RecordAudit(ctx.UserContext(), actorFromCtx(ctx), "image.create", "image", strconv.Itoa(img.ID), map[string]any{"url": img.URL})
	return ctx.Status(http.StatusCreated).JSON(img)
}

func (r *V1) getImage(ctx *fiber.Ctx) error {
	id, err := parseIDParam(ctx)
	if err != nil {
		return errorResponse(ctx, http.StatusBadRequest, "invalid id")
	}
	img, err := r.a.GetImage(ctx.UserContext(), id)
	if err != nil {
		r.l.Error(err, "restapi - v1 - getImage")
		return errorResponse(ctx, http.StatusNotFound, "image not found")
	}
	return ctx.Status(http.StatusOK).JSON(img)
}

func (r *V1) updateImage(ctx *fiber.Ctx) error {
	id, err := parseIDParam(ctx)
	if err != nil {
		return errorResponse(ctx, http.StatusBadRequest, "invalid id")
	}
	var body request.ImageUpdate
	if err = ctx.BodyParser(&body); err != nil {
		return errorResponse(ctx, http.StatusBadRequest, "invalid request body")
	}
	if err = r.v.Struct(body); err != nil {
		return errorResponse(ctx, http.StatusBadRequest, "invalid request body")
	}
	img, err := r.a.UpdateImage(ctx.UserContext(), entity.Image{
		ID:      id,
		URL:     body.URL,
		Source:  body.Source,
		GuildID: body.GuildID,
		AlbumID: body.AlbumID,
		FileID:  body.FileID,
	})
	if err != nil {
		r.l.Error(err, "restapi - v1 - updateImage")
		return errorResponse(ctx, http.StatusBadRequest, err.Error())
	}
	_ = r.a.RecordAudit(ctx.UserContext(), actorFromCtx(ctx), "image.update", "image", strconv.Itoa(id), map[string]any{"url": body.URL})
	return ctx.Status(http.StatusOK).JSON(img)
}

func (r *V1) deleteImage(ctx *fiber.Ctx) error {
	id, err := parseIDParam(ctx)
	if err != nil {
		return errorResponse(ctx, http.StatusBadRequest, "invalid id")
	}
	if err = r.a.DeleteImage(ctx.UserContext(), id); err != nil {
		r.l.Error(err, "restapi - v1 - deleteImage")
		return errorResponse(ctx, http.StatusBadRequest, "failed to delete image")
	}
	_ = r.a.RecordAudit(ctx.UserContext(), actorFromCtx(ctx), "image.delete", "image", strconv.Itoa(id), nil)
	return ctx.SendStatus(http.StatusNoContent)
}

func ruleFromBody(body request.DeliveryRuleWrite) entity.DeliveryRule {
	enabled := true
	if body.Enabled != nil {
		enabled = *body.Enabled
	}
	return entity.DeliveryRule{
		Name:         strings.TrimSpace(body.Name),
		GuildID:      strings.TrimSpace(body.GuildID),
		TriggerType:  strings.TrimSpace(body.TriggerType),
		ChannelID:    strings.TrimSpace(body.ChannelID),
		SendInterval: strings.TrimSpace(body.SendInterval),
		HistorySize:  body.HistorySize,
		Enabled:      enabled,

		MessageStyle: body.MessageStyle,
		AlbumFilter:  body.AlbumFilter.Normalized(),
		Selection:    entity.AlbumSelection(strings.TrimSpace(body.Selection)),
		SendMode:     entity.AlbumSendMode(strings.TrimSpace(body.SendMode)),
	}
}

func (r *V1) listRules(ctx *fiber.Ctx) error {
	rules, err := r.a.ListRules(ctx.UserContext())
	if err != nil {
		r.l.Error(err, "restapi - v1 - listRules")
		return errorResponse(ctx, http.StatusInternalServerError, "failed to list rules")
	}
	if rules == nil {
		rules = []entity.DeliveryRule{}
	}
	return ctx.Status(http.StatusOK).JSON(rules)
}

func (r *V1) createRule(ctx *fiber.Ctx) error {
	var body request.DeliveryRuleWrite
	if err := ctx.BodyParser(&body); err != nil {
		return errorResponse(ctx, http.StatusBadRequest, "invalid request body")
	}
	if err := r.v.Struct(body); err != nil {
		return errorResponse(ctx, http.StatusBadRequest, "invalid request body")
	}
	out, err := r.a.CreateRule(ctx.UserContext(), ruleFromBody(body), actorFromCtx(ctx))
	if err != nil {
		r.l.Error(err, "restapi - v1 - createRule")
		return errorResponse(ctx, http.StatusBadRequest, err.Error())
	}
	return ctx.Status(http.StatusCreated).JSON(out)
}

func (r *V1) getRule(ctx *fiber.Ctx) error {
	id, err := parseID64Param(ctx)
	if err != nil {
		return errorResponse(ctx, http.StatusBadRequest, "invalid id")
	}
	out, err := r.a.GetRule(ctx.UserContext(), id)
	if err != nil {
		return errorResponse(ctx, http.StatusNotFound, "rule not found")
	}
	return ctx.Status(http.StatusOK).JSON(out)
}

func (r *V1) updateRule(ctx *fiber.Ctx) error {
	id, err := parseID64Param(ctx)
	if err != nil {
		return errorResponse(ctx, http.StatusBadRequest, "invalid id")
	}
	var body request.DeliveryRuleWrite
	if err = ctx.BodyParser(&body); err != nil {
		return errorResponse(ctx, http.StatusBadRequest, "invalid request body")
	}
	if err = r.v.Struct(body); err != nil {
		return errorResponse(ctx, http.StatusBadRequest, "invalid request body")
	}
	out, err := r.a.UpdateRule(ctx.UserContext(), id, ruleFromBody(body), actorFromCtx(ctx))
	if err != nil {
		r.l.Error(err, "restapi - v1 - updateRule")
		return errorResponse(ctx, http.StatusBadRequest, err.Error())
	}
	return ctx.Status(http.StatusOK).JSON(out)
}

func (r *V1) deleteRule(ctx *fiber.Ctx) error {
	id, err := parseID64Param(ctx)
	if err != nil {
		return errorResponse(ctx, http.StatusBadRequest, "invalid id")
	}
	if err = r.a.DeleteRule(ctx.UserContext(), id, actorFromCtx(ctx)); err != nil {
		r.l.Error(err, "restapi - v1 - deleteRule")
		return errorResponse(ctx, http.StatusBadRequest, "failed to delete rule")
	}
	return ctx.SendStatus(http.StatusNoContent)
}

func (r *V1) getSyncSettings(ctx *fiber.Ctx) error {
	out, err := r.a.GetSyncSettings(ctx.UserContext())
	if err != nil {
		r.l.Error(err, "restapi - v1 - getSyncSettings")
		return errorResponse(ctx, http.StatusInternalServerError, "failed to get sync settings")
	}
	return ctx.Status(http.StatusOK).JSON(out)
}

// getMeta lists the send modes, triggers, selections and caption placeholders
// this build knows, for the dashboard's menus.
func (r *V1) getMeta(ctx *fiber.Ctx) error {
	return ctx.Status(http.StatusOK).JSON(entity.Meta())
}

func (r *V1) getOptions(ctx *fiber.Ctx) error {
	out, err := r.a.GetOptions(ctx.UserContext())
	if err != nil {
		r.l.Error(err, "restapi - v1 - getOptions")
		return errorResponse(ctx, http.StatusInternalServerError, "failed to get options")
	}
	return ctx.Status(http.StatusOK).JSON(out)
}

// patchOptions merges the fields in the body into the stored options; fields
// it leaves out keep their value.
func (r *V1) patchOptions(ctx *fiber.Ctx) error {
	out, err := r.a.UpdateOptions(ctx.UserContext(), json.RawMessage(ctx.Body()), actorFromCtx(ctx))
	if errors.Is(err, entity.ErrInvalidAppOptions) {
		return errorResponse(ctx, http.StatusBadRequest, err.Error())
	}
	if err != nil {
		r.l.Error(err, "restapi - v1 - patchOptions")
		return errorResponse(ctx, http.StatusInternalServerError, "failed to update options")
	}
	return ctx.Status(http.StatusOK).JSON(out)
}

func (r *V1) putSyncSettings(ctx *fiber.Ctx) error {
	var body request.SyncSettingsPut
	if err := ctx.BodyParser(&body); err != nil {
		return errorResponse(ctx, http.StatusBadRequest, "invalid request body")
	}
	if err := r.v.Struct(body); err != nil {
		return errorResponse(ctx, http.StatusBadRequest, "invalid request body")
	}
	out, err := r.a.UpdateSyncSettings(ctx.UserContext(), body.SyncInterval, actorFromCtx(ctx))
	if err != nil {
		r.l.Error(err, "restapi - v1 - putSyncSettings")
		return errorResponse(ctx, http.StatusBadRequest, err.Error())
	}
	return ctx.Status(http.StatusOK).JSON(out)
}

// getIngestKeyStatus reports whether a key is in force. The key itself is never
// returned — an admin can replace it, not read it back.
func (r *V1) getIngestKeyStatus(ctx *fiber.Ctx) error {
	configured, err := r.a.HasIngestAPIKey(ctx.UserContext())
	if err != nil {
		r.l.Error(err, "restapi - v1 - getIngestKeyStatus")
		return errorResponse(ctx, http.StatusInternalServerError, "failed to read the ingest key status")
	}
	return ctx.Status(http.StatusOK).JSON(fiber.Map{"configured": configured})
}

func (r *V1) putIngestKey(ctx *fiber.Ctx) error {
	var body request.IngestKeyPut
	if err := ctx.BodyParser(&body); err != nil {
		return errorResponse(ctx, http.StatusBadRequest, "invalid request body")
	}
	configured, err := r.a.SetIngestAPIKey(ctx.UserContext(), body.IngestAPIKey, actorFromCtx(ctx))
	if err != nil {
		r.l.Error(err, "restapi - v1 - putIngestKey")
		return errorResponse(ctx, http.StatusBadRequest, err.Error())
	}
	return ctx.Status(http.StatusOK).JSON(fiber.Map{"configured": configured})
}

func (r *V1) testRule(ctx *fiber.Ctx) error {
	id, err := parseID64Param(ctx)
	if err != nil {
		return errorResponse(ctx, http.StatusBadRequest, "invalid id")
	}
	var body request.RuleTest
	if err := ctx.BodyParser(&body); err != nil {
		body = request.RuleTest{}
	}
	job, err := r.a.TestRule(ctx.UserContext(), id, body.AlbumID, actorFromCtx(ctx))
	if err != nil {
		r.l.Error(err, "restapi - v1 - testRule")
		return errorResponse(ctx, http.StatusBadRequest, err.Error())
	}
	return ctx.Status(http.StatusAccepted).JSON(job)
}

// backfillCatalog queues a pass that posts every album a catalog rule's forum
// has no post for yet.
func (r *V1) backfillCatalog(ctx *fiber.Ctx) error {
	id, err := parseID64Param(ctx)
	if err != nil {
		return errorResponse(ctx, http.StatusBadRequest, "invalid id")
	}

	job, err := r.a.BackfillCatalog(ctx.UserContext(), id, actorFromCtx(ctx))
	if err != nil {
		if errors.Is(err, entity.ErrRuleNotFound) {
			return errorResponse(ctx, http.StatusNotFound, err.Error())
		}

		r.l.Error(err, "restapi - v1 - backfillCatalog")

		return errorResponse(ctx, http.StatusBadRequest, err.Error())
	}

	return ctx.Status(http.StatusAccepted).JSON(job)
}

func (r *V1) putMessageDefaults(ctx *fiber.Ctx) error {
	var body request.MessageDefaultsPut
	if err := ctx.BodyParser(&body); err != nil {
		return errorResponse(ctx, http.StatusBadRequest, "invalid request body")
	}
	out, err := r.a.UpdateMessageDefaults(ctx.UserContext(), body.MessageStyle, actorFromCtx(ctx))
	if err != nil {
		r.l.Error(err, "restapi - v1 - putMessageDefaults")
		return errorResponse(ctx, http.StatusBadRequest, err.Error())
	}
	return ctx.Status(http.StatusOK).JSON(out)
}

func (r *V1) triggerSyncNow(ctx *fiber.Ctx) error {
	job, err := r.a.TriggerSyncNow(ctx.UserContext(), actorFromCtx(ctx))
	if err != nil {
		r.l.Error(err, "restapi - v1 - triggerSyncNow")
		return errorResponse(ctx, http.StatusBadRequest, err.Error())
	}
	return ctx.Status(http.StatusAccepted).JSON(job)
}

func (r *V1) listJobs(ctx *fiber.Ctx) error {
	jobs := r.a.ListJobs(ctx.UserContext())
	if jobs == nil {
		jobs = []entity.Job{}
	}
	return ctx.Status(http.StatusOK).JSON(jobs)
}

func (r *V1) listSyncEvents(ctx *fiber.Ctx) error {
	offset, limit := clampPagination(parseIntQuery(ctx, "offset", 0), parseIntQuery(ctx, "limit", defaultListLimit))
	items, total, err := r.a.ListSyncEvents(ctx.UserContext(), offset, limit)
	if err != nil {
		r.l.Error(err, "restapi - v1 - listSyncEvents")
		return errorResponse(ctx, http.StatusInternalServerError, "failed to list sync events")
	}
	if items == nil {
		items = []entity.SyncEvent{}
	}
	return ctx.Status(http.StatusOK).JSON(response.Page[entity.SyncEvent]{
		Items:  items,
		Total:  total,
		Offset: offset,
		Limit:  limit,
	})
}

// listSyncEventMedia backs the Activity page's expanded row: the images the
// event was about, resolved from the names it recorded.
func (r *V1) listSyncEventMedia(ctx *fiber.Ctx) error {
	id, err := parseID64Param(ctx)
	if err != nil {
		return errorResponse(ctx, http.StatusBadRequest, "invalid id")
	}
	items, err := r.a.ListSyncEventMedia(ctx.UserContext(), id)
	if err != nil {
		r.l.Error(err, "restapi - v1 - listSyncEventMedia")
		return errorResponse(ctx, http.StatusNotFound, "sync event not found")
	}
	if items == nil {
		items = []entity.Image{}
	}
	return ctx.Status(http.StatusOK).JSON(items)
}

// listAlbumMedia backs the Albums page's expanded row.
// defaultAlbumMediaLimit matches the number of cells the dashboard's expanded
// album row renders.
const defaultAlbumMediaLimit = 6

func (r *V1) listAlbumFiles(ctx *fiber.Ctx) error {
	id, err := parseIDParam(ctx)
	if err != nil {
		return errorResponse(ctx, http.StatusBadRequest, "invalid id")
	}
	files, err := r.a.ListAlbumFiles(ctx.UserContext(), id)
	if err != nil {
		r.l.Error(err, "restapi - v1 - listAlbumFiles")
		return errorResponse(ctx, http.StatusNotFound, "album not found")
	}
	out := make([]response.AlbumFile, 0, len(files))
	for i := range files {
		out = append(out, response.NewAlbumFile(&files[i], true))
	}
	return ctx.Status(http.StatusOK).JSON(out)
}

func (r *V1) listAlbumMedia(ctx *fiber.Ctx) error {
	id, err := parseIDParam(ctx)
	if err != nil {
		return errorResponse(ctx, http.StatusBadRequest, "invalid id")
	}
	items, err := r.a.ListAlbumMedia(ctx.UserContext(), id, parseIntQuery(ctx, "limit", defaultAlbumMediaLimit))
	if err != nil {
		r.l.Error(err, "restapi - v1 - listAlbumMedia")
		return errorResponse(ctx, http.StatusNotFound, "album not found")
	}
	if items == nil {
		items = []entity.Image{}
	}
	return ctx.Status(http.StatusOK).JSON(items)
}

func (r *V1) listTaskRuns(ctx *fiber.Ctx) error {
	offset, limit := clampPagination(parseIntQuery(ctx, "offset", 0), parseIntQuery(ctx, "limit", defaultListLimit))
	q := repo.TaskRunListQuery{
		Source: strings.TrimSpace(ctx.Query("source")),
		Status: strings.TrimSpace(ctx.Query("status")),
	}
	// since is optional; a malformed one is refused rather than ignored, as
	// ignoring it would answer with runs the caller asked to leave out.
	if raw := strings.TrimSpace(ctx.Query("since")); raw != "" {
		since, perr := time.Parse(time.RFC3339, raw)
		if perr != nil {
			return errorResponse(ctx, http.StatusBadRequest, "since must be an RFC 3339 timestamp, e.g. 2026-12-12T00:00:00Z")
		}

		q.Since = since
	}
	items, total, err := r.a.ListTaskRuns(ctx.UserContext(), q, offset, limit)
	if err != nil {
		r.l.Error(err, "restapi - v1 - listTaskRuns")
		return errorResponse(ctx, http.StatusInternalServerError, "failed to list task runs")
	}
	if items == nil {
		items = []entity.TaskRun{}
	}
	return ctx.Status(http.StatusOK).JSON(response.Page[entity.TaskRun]{
		Items:  items,
		Total:  total,
		Offset: offset,
		Limit:  limit,
	})
}

// listTaskRunSources backs the System log page's source filter, which cannot be
// hardcoded: an ingest client names itself.
func (r *V1) listTaskRunSources(ctx *fiber.Ctx) error {
	sources, err := r.a.ListTaskRunSources(ctx.UserContext())
	if err != nil {
		r.l.Error(err, "restapi - v1 - listTaskRunSources")
		return errorResponse(ctx, http.StatusInternalServerError, "failed to list task run sources")
	}
	if sources == nil {
		sources = []string{}
	}
	return ctx.Status(http.StatusOK).JSON(sources)
}

func (r *V1) getSystemStatus(ctx *fiber.Ctx) error {
	out, err := r.a.GetSystemStatus(ctx.UserContext())
	if err != nil {
		r.l.Error(err, "restapi - v1 - getSystemStatus")
		return errorResponse(ctx, http.StatusInternalServerError, "failed to get system status")
	}
	return ctx.Status(http.StatusOK).JSON(out)
}

func (r *V1) triggerScheduleNow(ctx *fiber.Ctx) error {
	var body request.ScheduleTriggerNow
	if err := ctx.BodyParser(&body); err != nil {
		body = request.ScheduleTriggerNow{}
	}
	job, err := r.a.TriggerScheduleNow(ctx.UserContext(), strings.TrimSpace(body.ChannelID), actorFromCtx(ctx))
	if err != nil {
		r.l.Error(err, "restapi - v1 - triggerScheduleNow")
		return errorResponse(ctx, http.StatusBadRequest, err.Error())
	}
	return ctx.Status(http.StatusAccepted).JSON(job)
}

func (r *V1) sendAlbumTest(ctx *fiber.Ctx) error {
	id, err := parseIDParam(ctx)
	if err != nil {
		return errorResponse(ctx, http.StatusBadRequest, "invalid id")
	}
	var body request.AlbumSendTest
	if err := ctx.BodyParser(&body); err != nil {
		body = request.AlbumSendTest{}
	}
	job, err := r.a.SendAlbumTest(ctx.UserContext(), id, strings.TrimSpace(body.ChannelID), actorFromCtx(ctx))
	if err != nil {
		r.l.Error(err, "restapi - v1 - sendAlbumTest")
		return errorResponse(ctx, http.StatusBadRequest, err.Error())
	}
	return ctx.Status(http.StatusAccepted).JSON(job)
}
