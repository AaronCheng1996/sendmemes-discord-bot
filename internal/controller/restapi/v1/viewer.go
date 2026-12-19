package v1

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/controller/restapi/v1/response"
	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/repo"
	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/usecase"
	"github.com/AaronCheng1996/sendmemes-discord-bot/pkg/logger"
	"github.com/gofiber/fiber/v2"
)

const (
	defaultViewerPageSize = 30
	defaultFeedSize       = 12
	maxFavoriteIDs        = 200
	// mediaCacheControl lets the phone keep a file for a day. The URL is
	// signed per window, so a cached copy is only reused while it is valid.
	mediaCacheControl = "private, max-age=86400"
)

// Viewer serves sendmemes-web's read-only API.
type Viewer struct {
	v usecase.Viewer
	l logger.Interface
}

// NewViewerMediaRoute registers the signed media proxy. It sits outside the
// viewer key on purpose: an <img> or <video> element cannot send a header, so
// each URL carries its own signature instead.
func NewViewerMediaRoute(group fiber.Router, v usecase.Viewer, l logger.Interface) {
	h := &Viewer{v: v, l: l}
	group.Get("/media/:id/:variant", h.media)
}

// NewViewerRoutes registers the key-gated JSON routes.
func NewViewerRoutes(group fiber.Router, v usecase.Viewer, l logger.Interface) {
	h := &Viewer{v: v, l: l}
	group.Get("/albums", h.listAlbums)
	group.Get("/albums/random", h.randomAlbum) // before :id, which would swallow it
	group.Get("/albums/:id", h.getAlbum)
	group.Post("/albums/:id/like", h.likeAlbum)
	group.Get("/albums/:id/files/:name", h.albumFile)
	group.Get("/albums/:id/files/:name/raw", h.albumFileRaw)
	group.Get("/feed", h.feed)
}

func (h *Viewer) listAlbums(ctx *fiber.Ctx) error {
	offset := max(0, parseIntQuery(ctx, "offset", 0))
	limit := parseIntQuery(ctx, "limit", defaultViewerPageSize)
	limit = max(1, min(limit, maxListLimit))

	q := entity.ViewerAlbumQuery{
		Sort:   strings.ToLower(strings.TrimSpace(ctx.Query("sort"))),
		Search: strings.TrimSpace(ctx.Query("q")),
		IDs:    parseIDList(ctx.Query("ids"), maxFavoriteIDs),
	}
	// An ids= that parsed to nothing must not widen into "every album".
	if strings.TrimSpace(ctx.Query("ids")) != "" && len(q.IDs) == 0 {
		return ctx.JSON(response.Page[response.ViewerAlbum]{Items: []response.ViewerAlbum{}, Offset: offset, Limit: limit})
	}

	albums, total, err := h.v.ListAlbums(ctx.UserContext(), q, offset, limit)
	if err != nil {
		h.l.Error(err, "restapi - v1 - viewer listAlbums")
		return errorResponse(ctx, http.StatusInternalServerError, "failed to list albums")
	}

	items := make([]response.ViewerAlbum, 0, len(albums))
	for i := range albums {
		items = append(items, h.albumCard(&albums[i]))
	}
	return ctx.JSON(response.Page[response.ViewerAlbum]{Items: items, Total: total, Offset: offset, Limit: limit})
}

func (h *Viewer) getAlbum(ctx *fiber.Ctx) error {
	id, err := parseIDParam(ctx)
	if err != nil {
		return errorResponse(ctx, http.StatusBadRequest, "invalid id")
	}
	album, media, err := h.v.GetAlbum(ctx.UserContext(), id)
	if err != nil {
		return h.viewerError(ctx, err, "getAlbum")
	}

	out := response.ViewerAlbumDetail{
		ViewerAlbum: h.albumCard(&album),
		Media:       make([]response.ViewerMedia, 0, len(media)),
		Files:       make([]response.AlbumFile, 0, len(album.Files)),
	}
	for i := range media {
		out.Media = append(out.Media, h.mediaItem(&media[i], false))
	}
	for i := range album.Files {
		out.Files = append(out.Files, response.NewAlbumFile(&album.Files[i], false))
	}
	return ctx.JSON(out)
}

// albumFile sends one sidecar file's text. It is served as JSON or plain
// text and never sniffed, since its content is whatever the library holds.
func (h *Viewer) albumFile(ctx *fiber.Ctx) error {
	id, err := parseIDParam(ctx)
	if err != nil {
		return errorResponse(ctx, http.StatusBadRequest, "invalid id")
	}
	name, err := url.PathUnescape(ctx.Params("name"))
	if err != nil || name == "" {
		return errorResponse(ctx, http.StatusBadRequest, "invalid file name")
	}

	f, err := h.v.AlbumFile(ctx.UserContext(), id, name)
	if err != nil {
		return h.viewerError(ctx, err, "albumFile")
	}
	if f.Content == nil {
		return errorResponse(ctx, http.StatusNotFound, "the file's content is not kept: "+f.Error)
	}

	ctx.Set(fiber.HeaderContentType, sidecarContentType(name))
	ctx.Set(fiber.HeaderXContentTypeOptions, "nosniff")
	ctx.Set(fiber.HeaderCacheControl, "private, no-cache")
	return ctx.SendString(*f.Content)
}

// sidecarContentType is what a sidecar file is served as.
func sidecarContentType(name string) string {
	if strings.HasSuffix(strings.ToLower(name), ".json") {
		return fiber.MIMEApplicationJSONCharsetUTF8
	}
	return fiber.MIMETextPlainCharsetUTF8
}

// albumFileRaw streams one sidecar file's bytes from the media source, so a
// file too large or not text enough to be kept can still be read. Range is
// forwarded, which is what lets a client read one entry of a large archive
// without fetching the rest.
func (h *Viewer) albumFileRaw(ctx *fiber.Ctx) error {
	id, err := parseIDParam(ctx)
	if err != nil {
		return errorResponse(ctx, http.StatusBadRequest, "invalid id")
	}

	name, err := url.PathUnescape(ctx.Params("name"))
	if err != nil || name == "" {
		return errorResponse(ctx, http.StatusBadRequest, "invalid file name")
	}

	stream, err := h.v.OpenAlbumFile(ctx.UserContext(), id, name, ctx.Get(fiber.HeaderRange))
	switch {
	case errors.Is(err, repo.ErrUnsatisfiableRange):
		return ctx.SendStatus(http.StatusRequestedRangeNotSatisfiable)
	case errors.Is(err, entity.ErrViewerNotFound):
		return errorResponse(ctx, http.StatusNotFound, "not found")
	case err != nil:
		h.l.Error(err, "restapi - v1 - viewer albumFileRaw")

		return errorResponse(ctx, http.StatusBadGateway, "the file could not be read")
	}

	ctx.Set(fiber.HeaderXContentTypeOptions, "nosniff")
	ctx.Set(fiber.HeaderCacheControl, "private, no-cache")

	return sendStream(ctx, &stream, rawFileContentType(name))
}

// rawFileContentType is what a sidecar file's bytes are served as: a media
// type by its extension, JSON or text for the kinds the site reads as such,
// and anything else as opaque bytes. What the source says is not used, as a
// file server may call anything text/html.
func rawFileContentType(name string) string {
	if t := entity.ContentTypeOf(name); t != "application/octet-stream" {
		return t
	}

	switch strings.ToLower(path.Ext(name)) {
	case ".json":
		return fiber.MIMEApplicationJSONCharsetUTF8
	case ".txt":
		return fiber.MIMETextPlainCharsetUTF8
	}

	return fiber.MIMEOctetStream
}

// sendStream writes out a stream from the media source as contentType,
// passing on whether it answers a range.
func sendStream(ctx *fiber.Ctx, stream *repo.MediaStream, contentType string) error {
	ctx.Set(fiber.HeaderContentType, contentType)

	if stream.Ranged {
		ctx.Set(fiber.HeaderAcceptRanges, "bytes")
	}

	if stream.Partial {
		ctx.Status(http.StatusPartialContent)
		ctx.Set(fiber.HeaderContentRange, stream.ContentRange)
	}
	// fasthttp closes the body once it has been written out.
	return ctx.SendStream(stream.Body, int(stream.ContentLength))
}

func (h *Viewer) randomAlbum(ctx *fiber.Ctx) error {
	a, err := h.v.RandomAlbum(ctx.UserContext())
	if err != nil {
		return h.viewerError(ctx, err, "randomAlbum")
	}
	return ctx.JSON(fiber.Map{"id": a.ID})
}

func (h *Viewer) likeAlbum(ctx *fiber.Ctx) error {
	id, err := parseIDParam(ctx)
	if err != nil {
		return errorResponse(ctx, http.StatusBadRequest, "invalid id")
	}
	if err := h.v.LikeAlbum(ctx.UserContext(), id); err != nil {
		return h.viewerError(ctx, err, "likeAlbum")
	}
	return ctx.SendStatus(http.StatusNoContent)
}

func (h *Viewer) feed(ctx *fiber.Ctx) error {
	items, err := h.v.Feed(ctx.UserContext(), parseIntQuery(ctx, "limit", defaultFeedSize))
	if err != nil {
		h.l.Error(err, "restapi - v1 - viewer feed")
		return errorResponse(ctx, http.StatusInternalServerError, "failed to load feed")
	}
	out := make([]response.ViewerMedia, 0, len(items))
	for i := range items {
		out = append(out, h.mediaItem(&items[i], true))
	}
	return ctx.JSON(fiber.Map{"items": out})
}

// media relays one file. Range requests pass straight through to the source,
// which is what lets a phone seek a video without downloading all of it.
func (h *Viewer) media(ctx *fiber.Ctx) error {
	id, err := parseIDParam(ctx)
	if err != nil {
		return ctx.SendStatus(http.StatusNotFound)
	}
	variant, err := entity.ParseMediaVariant(ctx.Params("variant"))
	if err != nil {
		return ctx.SendStatus(http.StatusNotFound)
	}
	exp, err := strconv.ParseInt(ctx.Query("exp"), 10, 64)
	if err != nil || !h.v.VerifyMedia(id, variant, exp, ctx.Query("sig")) {
		return ctx.SendStatus(http.StatusForbidden)
	}

	stream, err := h.v.OpenMedia(ctx.UserContext(), id, variant, ctx.Get(fiber.HeaderRange))
	switch {
	case errors.Is(err, repo.ErrUnsatisfiableRange):
		return ctx.SendStatus(http.StatusRequestedRangeNotSatisfiable)
	case errors.Is(err, entity.ErrViewerNotFound):
		return ctx.SendStatus(http.StatusNotFound)
	case err != nil:
		h.l.Error(err, "restapi - v1 - viewer media")
		return ctx.SendStatus(http.StatusBadGateway)
	}

	ctx.Set(fiber.HeaderCacheControl, mediaCacheControl)

	return sendStream(ctx, &stream, stream.ContentType)
}

func (h *Viewer) viewerError(ctx *fiber.Ctx, err error, op string) error {
	if errors.Is(err, entity.ErrViewerNotFound) {
		return errorResponse(ctx, http.StatusNotFound, "not found")
	}
	h.l.Error(err, "restapi - v1 - viewer "+op)
	return errorResponse(ctx, http.StatusInternalServerError, "request failed")
}

func (h *Viewer) albumCard(a *entity.ViewerAlbum) response.ViewerAlbum {
	card := response.ViewerAlbum{
		ID:         a.Album.ID,
		Name:       a.Album.Name,
		Path:       a.Album.SourcePath,
		Mode:       string(a.Album.SendMode),
		Display:    string(a.Album.EffectiveDisplay()),
		MediaCount: a.Album.MediaCount,
		Likes:      a.Album.PositiveRating,
		UpdatedAt:  a.Album.UpdatedAt,
		NSFW:       a.Album.IsNSFW(),

		FilesUpdatedAt: a.Album.FilesUpdatedAt,
	}
	if a.CoverImageID > 0 {
		card.CoverURL = h.mediaURL(a.CoverImageID, entity.MediaVariantThumb)
	}
	if a.Album.HasAttributes() {
		card.Attributes = a.Album.Attributes
	}
	return card
}

func (h *Viewer) mediaItem(m *entity.Image, withAlbum bool) response.ViewerMedia {
	item := response.ViewerMedia{
		ID:       m.ID,
		Kind:     m.Kind,
		Name:     m.URL,
		Size:     m.SizeBytes,
		IsCover:  m.IsCover,
		ThumbURL: h.mediaURL(m.ID, entity.MediaVariantThumb),
		URL:      h.mediaURL(m.ID, entity.MediaVariantOriginal),
	}
	if withAlbum {
		item.AlbumID, item.AlbumName = m.AlbumID, m.AlbumName
	}
	return item
}

// mediaURL is relative to the API base; the client prefixes it.
func (h *Viewer) mediaURL(imageID int, variant entity.MediaVariant) string {
	exp, sig := h.v.SignMedia(imageID, variant)
	return fmt.Sprintf("/v1/viewer/media/%d/%s?exp=%d&sig=%s", imageID, variant, exp, sig)
}

// parseIDList reads a comma-separated id list, dropping anything that is not a
// positive integer and stopping at limit entries.
func parseIDList(raw string, limit int) []int {
	var ids []int
	for part := range strings.SplitSeq(raw, ",") {
		if len(ids) == limit {
			break
		}
		if n, err := strconv.Atoi(strings.TrimSpace(part)); err == nil && n > 0 {
			ids = append(ids, n)
		}
	}
	return ids
}
