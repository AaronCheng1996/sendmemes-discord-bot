// Sync discovery notifications: posting a sync's new albums and files to
// every delivery rule whose new_album / new_files trigger and album scope
// match. Removals and renames stay in the activity log and are never posted.

package discord

import (
	"context"
	"fmt"
	"strings"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
)

const (
	// maxSyncNotifyMessages caps how many discovery events one sync run notifies
	// about, guarding against a flood when many albums change at once.
	maxSyncNotifyMessages = 20
	// maxNotifyVideoLinks caps how many video links one discovery notification posts.
	maxNotifyVideoLinks = 5
)

// notifySyncEvents posts discovered content to every enabled delivery rule whose
// trigger matches each event (new_album / new_files). Nothing is sent for the
// initial import (avoids flooding a freshly seeded database).
func (b *Bot) notifySyncEvents(ctx context.Context, report entity.SyncReport) {
	if len(report.Events) == 0 {
		return
	}
	if report.InitialImport {
		b.vlog("sync notify: initial import (%d albums), skipping Discord notifications", len(report.Events))
		return
	}

	for i, ev := range report.Events {
		if i >= maxSyncNotifyMessages {
			b.vlog("sync notify: reached %d-event cap, skipping the rest", maxSyncNotifyMessages)
			break
		}
		trigger := entity.SyncEventTriggerType(ev.EventType)
		if trigger == "" {
			// Removals and renames have no matching rule trigger; report.Notices
			// already keeps them out of this loop, so this only guards a future
			// event type that forgets to.
			continue
		}
		rules, err := b.rulesUC.ListActiveByTrigger(ctx, trigger)
		if err != nil {
			b.l.Error(fmt.Errorf("notifySyncEvents ListActiveByTrigger: %w", err))
			continue
		}
		for _, rule := range rules {
			// A rule scoped to part of the library ignores everything outside
			// it, which is what lets one channel carry the crawler's finds and
			// another carry the rest.
			if !rule.AlbumFilter.Matches(ev.AlbumPath) {
				b.vlog("sync notify: rule %d skips %q (albums=%s, path=%q)",
					rule.ID, ev.AlbumName, rule.AlbumFilter.Describe(), ev.AlbumPath)
				continue
			}
			b.postDiscoveredMedia(ctx, rule, ev)
		}
	}
}

// postDiscoveredMedia posts an event's newly discovered media to channelID.
//
// Everything that fits the channel's upload budget goes into one size-fitted
// attachment message (up to albumBatchSize), videos included — Discord plays an
// uploaded clip inline, so a small one belongs with the images rather than
// behind a link. Only a video too large to upload falls back to a permanent
// pCloud public link. Falls back to a plain text summary when nothing can be
// resolved.
func (b *Bot) postDiscoveredMedia(ctx context.Context, rule entity.DeliveryRule, ev entity.SyncEvent) {
	channelID := rule.ChannelID
	// Discovery posts honour the same three-layer style as scheduled sends, minus
	// the album layer (a SyncEvent has no send config). An unset body keeps the
	// generated "N new images" summary.
	style := entity.MergeMessageStyle(b.appStyle(ctx), rule.Style())
	sc := sendContext{RuleName: rule.Name, ChannelID: channelID}
	caption := formatSyncEventMessage(ev)
	// SyncEvent carries only id+name, not a full Album (no send mode/rating to
	// look up here) — albumEmbed degrades gracefully for the missing fields.
	album := entity.Album{ID: ev.AlbumID, Name: ev.AlbumName, SourcePath: ev.AlbumPath}
	// Its attributes are read, though, for the {attr.*} placeholders. A
	// failed read only leaves those verbatim.
	if full, err := b.imagesUC.GetAlbumByID(ctx, ev.AlbumID); err == nil {
		album.Attributes = full.Attributes
	}
	// The album totals are what a caption's "now at N files" line reports, so
	// they are read once per notification rather than per message below.
	counts := b.albumCounts(ctx, ev.AlbumID)

	budget := b.uploadLimit(channelID)
	attachable, linkOnly := splitByUploadability(ev.NewMedia, budget)

	posted := false

	// Everything small enough travels as an attachment, clips alongside stills.
	if len(attachable) > 0 {
		pool := attachable
		if len(pool) > albumPoolSize {
			pool = pool[:albumPoolSize]
		}
		entries, err := b.downloadPool(ctx, pool)
		if err != nil {
			b.l.Error(fmt.Errorf("postDiscoveredMedia downloadPool %q: %w", ev.AlbumName, err))
		} else if selected := fitToLimit(b.l, entries, albumBatchSize, budget); len(selected) > 0 {
			desc := caption
			if len(attachable) > len(selected) {
				desc += fmt.Sprintf(" (showing %d of %d)", len(selected), len(attachable))
			}
			files := selected
			msg := syncMessage(style, ev, album, len(selected), counts, sc, desc)
			if sent := b.sendStyled(sc, channelID, album, msg, b.resolveThumbURL(ctx, attachable), firstEmbeddableName(files), files, nil); sent != nil {
				posted = true
				// In a forum the first message opened a post; the links
				// belong in it rather than in a second post.
				channelID = sent.ChannelID
			}
		}
	}

	// Only what Discord will not take gets a link instead.
	if len(linkOnly) > 0 {
		links := make([]string, 0, maxNotifyVideoLinks)
		for i, v := range linkOnly {
			if i >= maxNotifyVideoLinks {
				break
			}
			url, err := b.imagesUC.ResolvePublicURL(ctx, v)
			if err != nil {
				b.l.Error(fmt.Errorf("postDiscoveredMedia ResolvePublicURL %q: %w", ev.AlbumName, err))
				continue
			}
			links = append(links, url)
		}
		if len(links) > 0 {
			var sb strings.Builder
			if !posted {
				sb.WriteString(caption)
				sb.WriteString("\n")
			}
			sb.WriteString(strings.Join(links, "\n"))
			if len(linkOnly) > len(links) {
				fmt.Fprintf(&sb, "\n…and %d more too large to upload", len(linkOnly)-len(links))
			}
			msg := syncMessage(style, ev, album, len(links), counts, sc, sb.String())
			if b.sendStyled(sc, channelID, album, msg, "", "", nil, nil) != nil {
				posted = true
			}
		}
	}

	// Nothing resolvable (e.g. counts-only event) — post the text summary.
	if !posted {
		msg := syncMessage(style, ev, album, 0, counts, sc, caption)
		if b.sendStyled(sc, channelID, album, msg, "", "", nil, nil) == nil {
			b.l.Error(fmt.Errorf("postDiscoveredMedia fallback %q: failed to send", ev.AlbumName))
		}
	}
}

// syncMessage applies a discovery notification's resolved style: the rule's
// title/embed preference are honoured, while the body defaults to the generated
// summary unless the rule explicitly overrides it.
func syncMessage(style entity.MessageStyle, ev entity.SyncEvent, album entity.Album, shown int, counts albumCounts, sc sendContext, summary string) renderedMessage {
	tokens := discoveryTokens(album, ev, shown, counts, sc)
	return renderMessage(style, tokens, summary, sc.Test)
}

// splitByUploadability divides newly discovered media into what can be attached
// to a message and what has to be linked instead.
//
// Only videos are ever linked, and only when their recorded size rules out an
// upload. The size is checked here rather than after downloading because a clip
// too large to send is also the one most expensive to fetch and throw away.
// An unrecorded size (0) counts as too large: sync stamps every file it
// ingests, so a missing one means something unusual enough not to gamble a
// download on.
func splitByUploadability(media []entity.Image, budget int) (attachable, linkOnly []entity.Image) {
	for _, m := range media {
		if m.Kind == entity.MediaKindVideo && (m.SizeBytes <= 0 || m.SizeBytes > int64(budget)) {
			linkOnly = append(linkOnly, m)
			continue
		}
		attachable = append(attachable, m)
	}
	return attachable, linkOnly
}

// formatSyncEventMessage renders one sync event as a Discord message line, e.g.
// "🆕 **Name** — new album: 3 images, 1 video" or "📥 **Name** — +2 images".
func formatSyncEventMessage(ev entity.SyncEvent) string {
	var counts []string
	if ev.NewImages > 0 {
		counts = append(counts, countPhrase(ev.NewImages, "image"))
	}
	if ev.NewVideos > 0 {
		counts = append(counts, countPhrase(ev.NewVideos, "video"))
	}

	if ev.EventType == entity.SyncEventAlbumCreated {
		detail := strings.Join(counts, ", ")
		if detail == "" {
			detail = "empty"
		}
		return fmt.Sprintf("🆕 **%s** — new album: %s", ev.AlbumName, detail)
	}

	for i := range counts {
		counts[i] = "+" + counts[i]
	}
	return fmt.Sprintf("📥 **%s** — %s", ev.AlbumName, strings.Join(counts, ", "))
}

// countPhrase renders a count with a naively pluralized noun ("1 image", "3 videos").
func countPhrase(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}
