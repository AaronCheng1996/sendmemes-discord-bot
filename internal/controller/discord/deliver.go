// Typed album delivery: deliverAlbum dispatches on the album's send mode
// (see deliverers) to build and post one styled message. Scheduled sends and the dashboard's test previews go through it;
// sync discovery posts are built separately in scheduler.go.

package discord

import (
	"context"
	"fmt"
	"strings"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
	"github.com/bwmarrin/discordgo"
)

// deliverAlbum sends album to channelID according to album.SendMode and returns
// the root Discord message (nil on failure). sc describes the delivery itself
// (test preview, originating rule) and supplies the context-dependent caption
// placeholders; base is the app defaults merged with the delivery rule, on top
// of which the album's own style wins. album.SendConfigJSON is parsed once here into an
// AlbumSendConfig and threaded into every delivery path: Custom mode honors
// all of its fields (BatchSize/IncludeCover/Ordered/Caption/NSFW), while the
// other modes honor the fields that are meaningful for their fixed shape
// (BatchSize where the mode has a variable-size batch, Caption and NSFW
// always). Delivery formats:
//   - Random/default: a size-fitted batch of random images (cover-first).
//   - Custom: batch built per the album's send config (see deliverCustom).
//   - Single: exactly one random image (no cover pinning — see deliverSingle).
//   - Order: an ordered comic; first batch only, /full_album for the rest.
//   - Video: one random video as an attachment (small) or public link (large).
func (b *Bot) deliverAlbum(ctx context.Context, channelID string, album entity.Album, sc sendContext, base entity.MessageStyle) *discordgo.Message {
	// A scheduled rule may fix the format of everything it posts. The album's
	// send config (batch size, caption, NSFW) still applies on top of it.
	album.SendMode = effectiveSendMode(album.SendMode, sc)

	cfg, err := entity.ParseAlbumSendConfig(album.SendConfigJSON)
	if err != nil {
		b.l.Error(fmt.Errorf("deliverAlbum %q: invalid send_config_json, using defaults: %w", album.Name, err))
		cfg = entity.AlbumSendConfig{}
	}
	// The album is the top layer: base already carries app defaults merged with
	// the delivery rule, so per-field overrides here win.
	style := entity.MergeMessageStyle(base, cfg.Style())

	deliver, ok := deliverers()[album.SendMode]
	if !ok {
		deliver = (*Bot).deliverRandom
	}

	return deliver(b, ctx, channelID, album, sc, style, cfg)
}

// deliverFunc posts one album in one send mode.
type deliverFunc func(b *Bot, ctx context.Context, channelID string, album entity.Album, sc sendContext, style entity.MessageStyle, cfg entity.AlbumSendConfig) *discordgo.Message

// deliverers maps each send mode in entity.SendModes to how it posts. A test
// fails if a mode has no entry; an album whose stored mode has none posts as
// Random.
func deliverers() map[entity.AlbumSendMode]deliverFunc {
	return map[entity.AlbumSendMode]deliverFunc{
		entity.AlbumSendModeRandom: (*Bot).deliverRandom,
		entity.AlbumSendModeSingle: (*Bot).deliverSingle,
		entity.AlbumSendModeOrder:  (*Bot).deliverComic,
		entity.AlbumSendModeVideo:  (*Bot).deliverVideo,
		entity.AlbumSendModeCustom: (*Bot).deliverCustom,
	}
}

// effectiveSendMode is the mode a delivery posts an album in: the rule's
// override when it has one, the album's own mode otherwise.
func effectiveSendMode(own entity.AlbumSendMode, sc sendContext) entity.AlbumSendMode {
	if sc.SendMode != "" {
		return sc.SendMode
	}

	return own
}

// firstEmbeddableName names the attachment an embed should render large.
//
// Only a still image works there — pointing embed.Image at a video leaves an
// empty frame — so it skips past any video in the batch, and returns "" when
// the batch is all video. The video still uploads and Discord gives it its own
// inline player below the embed.
func firstEmbeddableName(files []fileEntry) string {
	for _, f := range files {
		if kind, ok := entity.KindOfExtension(f.name); ok && kind == entity.MediaKindImage {
			return f.name
		}
	}
	return ""
}

// batchSizeOrDefault returns cfg.BatchSize when positive, else fall.
func batchSizeOrDefault(cfg entity.AlbumSendConfig, fall int) int {
	if cfg.BatchSize > 0 {
		return cfg.BatchSize
	}
	return fall
}

// spoilerPrefix marks an attachment as a spoiler in Discord (auto-blurred until
// clicked) when applied as a filename prefix.
const spoilerPrefix = "SPOILER_"

// applySpoiler prefixes every file's name with spoilerPrefix when nsfw is set,
// so config.NSFW albums post their attachments blurred behind a click-to-reveal.
// It renames in place.
func applySpoiler(files []fileEntry, nsfw bool) {
	if !nsfw {
		return
	}
	for i := range files {
		if !strings.HasPrefix(files[i].name, spoilerPrefix) {
			files[i].name = spoilerPrefix + files[i].name
		}
	}
}

// excludeCover returns imgs without any image flagged as the album cover,
// used by deliverCustom when send-config IncludeCover is explicitly false.
func excludeCover(imgs []entity.Image) []entity.Image {
	out := make([]entity.Image, 0, len(imgs))
	for _, img := range imgs {
		if !img.IsCover {
			out = append(out, img)
		}
	}
	return out
}

// resolveThumbURL returns a public thumbnail URL for the first of imgs, used
// as the embed's small corner thumbnail. Thumbnails are a nice-to-have, not
// required for delivery to succeed, so any failure (or an empty imgs) just
// means no thumbnail rather than an aborted send.
func (b *Bot) resolveThumbURL(ctx context.Context, imgs []entity.Image) string {
	for _, img := range imgs {
		// A video has no still to thumbnail, so keep looking.
		if img.Kind == entity.MediaKindVideo {
			continue
		}
		if url, err := b.imagesUC.ResolvePreviewURL(ctx, img); err == nil {
			return url
		}
		return ""
	}
	return ""
}

// deliverRandom sends a size-fitted batch of random images (cover-first) with a
// "Full album" button that expands the whole album into a thread on demand.
// cfg.BatchSize overrides the batch/pool size; cfg.Caption arrives through the
// album's style layer (see deliverAlbum) and cfg.NSFW through applySpoiler.
func (b *Bot) deliverRandom(ctx context.Context, channelID string, album entity.Album, sc sendContext, style entity.MessageStyle, cfg entity.AlbumSendConfig) *discordgo.Message {
	batchSize := batchSizeOrDefault(cfg, albumBatchSize)
	imgs, err := b.imagesUC.GetAlbumBatch(ctx, album, batchSize*2)
	if err != nil {
		b.l.Error(fmt.Errorf("deliverAlbum random GetAlbumBatch %q: %w", album.Name, err))
		return nil
	}
	files, err := b.downloadAndFitN(ctx, channelID, imgs, batchSize)
	if err != nil {
		b.reportDeliveryFailure(channelID, album, err)
		return nil
	}
	applySpoiler(files, cfg.NSFW)
	counts := b.albumCounts(ctx, album.ID)
	msg := albumMessage(style, album, len(files), counts.totalOr(len(imgs)), counts, sc)

	return b.sendStyled(sc, channelID, album, msg, b.resolveThumbURL(ctx, imgs), firstEmbeddableName(files), files, fullAlbumButtonRow(album.ID))
}

// deliverSingle sends exactly one *random* image from the album — cover
// pinning is a batch-mode concept (so the cover always leads a multi-image
// post); Single has no "rest of the batch" for the cover to lead, so it picks
// uniformly at random like everything else instead of always being the cover.
// The image count is fixed by definition, so cfg.BatchSize does not apply;
// cfg.Caption/cfg.NSFW still do.
func (b *Bot) deliverSingle(ctx context.Context, channelID string, album entity.Album, sc sendContext, style entity.MessageStyle, cfg entity.AlbumSendConfig) *discordgo.Message {
	imgs, err := b.imagesUC.GetRandomFromAlbum(ctx, album.ID, 1)
	if err != nil {
		b.l.Error(fmt.Errorf("deliverAlbum single GetRandomFromAlbum %q: %w", album.Name, err))
		return nil
	}
	files, err := b.downloadPool(ctx, imgs)
	if err != nil {
		b.reportDeliveryFailure(channelID, album, err)
		return nil
	}
	applySpoiler(files, cfg.NSFW)
	counts := b.albumCounts(ctx, album.ID)
	msg := albumMessage(style, album, len(files), counts.totalOr(len(imgs)), counts, sc)

	return b.sendStyled(sc, channelID, album, msg, b.resolveThumbURL(ctx, imgs), firstEmbeddableName(files), files, fullAlbumButtonRow(album.ID))
}

// deliverComic sends the album as an ordered comic: only the first ordered
// batch (up to albumBatchSize pages within the Discord size limit) is posted to
// the channel, with a Full-album button for the rest. Page order is never
// shuffled.
func (b *Bot) deliverComic(ctx context.Context, channelID string, album entity.Album, sc sendContext, style entity.MessageStyle, cfg entity.AlbumSendConfig) *discordgo.Message {
	batchSize := batchSizeOrDefault(cfg, albumBatchSize)
	pages, err := b.imagesUC.GetComicPages(ctx, album)
	if err != nil {
		b.l.Error(fmt.Errorf("deliverAlbum comic GetComicPages %q: %w", album.Name, err))
		return nil
	}
	pool, err := b.downloadPool(ctx, pages)
	if err != nil {
		b.l.Error(fmt.Errorf("deliverAlbum comic downloadPool %q: %w", album.Name, err))
		return nil
	}
	chunks, _ := chunkOrdered(b.l, pool, batchSize, b.uploadLimit(channelID))
	if len(chunks) == 0 {
		b.l.Warn("deliverAlbum comic: no pages fit within Discord size limit (album %q)", album.Name)
		return nil
	}

	first := chunks[0]
	totalPages := len(pages)
	files := first
	applySpoiler(files, cfg.NSFW)

	counts := b.albumCounts(ctx, album.ID)
	msg := albumMessage(style, album, len(first), counts.totalOr(totalPages), counts, sc)
	if len(first) < totalPages {
		msg.Body += "\nUse the button below for the rest."
	}

	return b.sendStyled(sc, channelID, album, msg, b.resolveThumbURL(ctx, pages), firstEmbeddableName(files), files, fullAlbumButtonRow(album.ID))
}

// deliverVideo posts one random video from the album. Videos within the
// channel's upload budget are uploaded as attachments; larger or unknown-size
// videos are posted as a permanent pCloud public link. Returns nil (sending nothing) when the
// album has no videos.
func (b *Bot) deliverVideo(ctx context.Context, channelID string, album entity.Album, sc sendContext, style entity.MessageStyle, cfg entity.AlbumSendConfig) *discordgo.Message {
	video, found, err := b.imagesUC.GetRandomVideo(ctx, album.ID)
	if err != nil {
		b.l.Error(fmt.Errorf("deliverAlbum video GetRandomVideo %q: %w", album.Name, err))
		return nil
	}
	if !found {
		b.l.Warn("deliverAlbum video: album %q has no videos", album.Name)
		return nil
	}

	counts := b.albumCounts(ctx, album.ID)
	msg := albumMessage(style, album, 1, counts.videosOr(1), counts, sc)
	// Video attachments don't render through embed.Image (Discord embeds only
	// preview static images), so the video is just a sibling file attachment.
	if video.SizeBytes > 0 && video.SizeBytes <= int64(b.uploadLimit(channelID)) {
		files, derr := b.downloadPool(ctx, []entity.Image{video})
		if derr != nil {
			b.l.Error(fmt.Errorf("deliverAlbum video download %q: %w", album.Name, derr))
			return nil
		}
		applySpoiler(files, cfg.NSFW)

		return b.sendStyled(sc, channelID, album, msg, "", "", files, nil)
	}

	// Over the upload limit or unknown size: fall back to a permanent public link.
	url, rerr := b.imagesUC.ResolvePublicURL(ctx, video)
	if rerr != nil {
		b.l.Error(fmt.Errorf("deliverAlbum video ResolvePublicURL %q: %w", album.Name, rerr))
		return nil
	}
	msg.Body = strings.TrimSpace(msg.Body + "\n" + url)

	return b.sendStyled(sc, channelID, album, msg, "", "", nil, nil)
}

// deliverCustom builds a batch fully driven by the album's send config: unlike
// the other modes (which have a fixed shape), Custom mode reads BatchSize,
// IncludeCover, Ordered, Caption, and NSFW to decide exactly what goes out.
// Ordered=true walks the album in natural filename order (like Order mode);
// otherwise images are picked cover-first + random (like Random mode).
// IncludeCover=false drops the cover from either listing before batching.
func (b *Bot) deliverCustom(ctx context.Context, channelID string, album entity.Album, sc sendContext, style entity.MessageStyle, cfg entity.AlbumSendConfig) *discordgo.Message {
	batchSize := batchSizeOrDefault(cfg, albumBatchSize)

	var imgs []entity.Image
	var err error
	if cfg.Ordered {
		imgs, err = b.imagesUC.GetComicPages(ctx, album)
	} else {
		imgs, err = b.imagesUC.GetAlbumBatch(ctx, album, batchSize*2)
	}
	if err != nil {
		b.l.Error(fmt.Errorf("deliverAlbum custom fetch %q: %w", album.Name, err))
		return nil
	}
	if cfg.IncludeCover != nil && !*cfg.IncludeCover {
		imgs = excludeCover(imgs)
	}
	if len(imgs) == 0 {
		b.l.Warn("deliverAlbum custom: album %q has no images to send after config filtering", album.Name)
		return nil
	}

	var files []fileEntry
	var sent, total int
	if cfg.Ordered {
		pool, derr := b.downloadPool(ctx, imgs)
		if derr != nil {
			b.l.Error(fmt.Errorf("deliverAlbum custom downloadPool %q: %w", album.Name, derr))
			return nil
		}
		chunks, _ := chunkOrdered(b.l, pool, batchSize, b.uploadLimit(channelID))
		if len(chunks) == 0 {
			b.l.Warn("deliverAlbum custom: no images fit within Discord size limit (album %q)", album.Name)
			return nil
		}
		files = chunks[0]
		sent, total = len(chunks[0]), len(imgs)
	} else {
		files, err = b.downloadAndFitN(ctx, channelID, imgs, batchSize)
		if err != nil {
			b.reportDeliveryFailure(channelID, album, err)
			return nil
		}
		sent, total = len(files), len(imgs)
	}
	applySpoiler(files, cfg.NSFW)

	counts := b.albumCounts(ctx, album.ID)
	msg := albumMessage(style, album, sent, counts.totalOr(total), counts, sc)

	return b.sendStyled(sc, channelID, album, msg, b.resolveThumbURL(ctx, imgs), firstEmbeddableName(files), files, fullAlbumButtonRow(album.ID))
}
