// Resolving what a post looks like before it is rendered: the app-wide
// and delivery-rule style layers (deliverAlbum folds in the album's own),
// and the album counts behind the {album_*} placeholders. Rendering the
// result into text or an embed lives in message.go.

package discord

import (
	"context"
	"fmt"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
)

// appStyle loads the app-wide message defaults, falling back to an empty layer
// (built-in defaults) when the settings cannot be read.
func (b *Bot) appStyle(ctx context.Context) entity.MessageStyle {
	settings, err := b.appSettingsUC.Get(ctx)
	if err != nil {
		b.l.Error(fmt.Errorf("appStyle: %w", err))
		return entity.MessageStyle{}
	}
	return settings.Style()
}

// baseStyleForChannel resolves the app defaults merged with the scheduled rule
// that targets channelID, if any, and returns that rule (the zero rule when
// none does). Test sends and manual triggers use it so the preview matches what
// the real scheduled post will look like — without it a rule's title/body/embed
// settings, album scope and selection would be silently ignored.
func (b *Bot) baseStyleForChannel(ctx context.Context, channelID string) (entity.MessageStyle, entity.DeliveryRule) {
	style := b.appStyle(ctx)
	rules, err := b.rulesUC.ListActiveByTrigger(ctx, entity.TriggerScheduled)
	if err != nil {
		b.l.Error(fmt.Errorf("baseStyleForChannel: %w", err))

		return style, entity.DeliveryRule{}
	}
	for _, rule := range rules {
		if rule.ChannelID == channelID {
			return entity.MergeMessageStyle(style, rule.Style()), rule
		}
	}

	return style, entity.DeliveryRule{}
}

// albumCounts reads how much media the album holds, for the {album_*}
// placeholders. A failure is not worth aborting a send over: the counts come
// back unknown, which leaves those placeholders unexpanded.
func (b *Bot) albumCounts(ctx context.Context, albumID int) albumCounts {
	images, videos, err := b.imagesUC.CountAlbumMedia(ctx, albumID)
	if err != nil {
		b.l.Error(fmt.Errorf("albumCounts %d: %w", albumID, err))
		return albumCounts{}
	}
	return albumCounts{Images: images, Videos: videos, Known: true}
}

// albumMessage resolves style for one album delivery. defaultTotal is what the
// built-in "(showing X of Y)" caption compares shown against — the album's
// images for the image modes, its videos for Video mode.
func albumMessage(style entity.MessageStyle, album entity.Album, shown, defaultTotal int, counts albumCounts, sc sendContext) renderedMessage {
	tokens := albumTokens(album, shown, counts, sc)
	return renderMessage(style, tokens, defaultCaption(album, shown, defaultTotal), sc.Test)
}
