// Posting a whole album into a thread, page by page. Shared by the
// /full_album command, the !full_album prefix command and the Full album
// and continue buttons; packs with chunkOrdered, never fitToLimit.

package discord

import (
	"context"
	"fmt"
	"strings"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
	"github.com/bwmarrin/discordgo"
)

// fullAlbumPost is everything the three /full_album entry points look up before
// any of them can open a thread. They differ in where the thread hangs and how
// they reply, not in what they need loaded.
type fullAlbumPost struct {
	Album    entity.Album
	Cover    entity.Image
	HasCover bool
	Images   []entity.Image // non-cover, ordered by id
}

// Total counts the cover alongside the album's other images.
func (p fullAlbumPost) Total() int {
	if p.HasCover {
		return len(p.Images) + 1
	}
	return len(p.Images)
}

// loadFullAlbum reads an album by name for a full-album post, treating an empty
// album as a failure since there is nothing to open a thread for. The returned
// error is already worded for a channel.
func (b *Bot) loadFullAlbum(ctx context.Context, albumName string) (fullAlbumPost, error) {
	cover, hasCover, err := b.imagesUC.GetAlbumCover(ctx, albumName)
	if err != nil {
		b.l.Error(fmt.Errorf("loadFullAlbum GetAlbumCover %q: %w", albumName, err))
		return fullAlbumPost{}, fmt.Errorf("album **%s** not found", albumName)
	}
	imgs, err := b.imagesUC.GetFullAlbum(ctx, albumName)
	if err != nil {
		b.l.Error(fmt.Errorf("loadFullAlbum GetFullAlbum %q: %w", albumName, err))
		return fullAlbumPost{}, fmt.Errorf("album **%s** not found", albumName)
	}
	post := fullAlbumPost{
		Album:    albumRefFrom(albumName, cover, hasCover, imgs),
		Cover:    cover,
		HasCover: hasCover,
		Images:   imgs,
	}
	if post.Total() == 0 {
		return fullAlbumPost{}, fmt.Errorf("album **%s** is empty", albumName)
	}
	return post, nil
}

// albumThread returns where a full-album post requested in channelID goes: a
// new thread hung off messageID, or channelID itself when that is already a
// thread (a forum post among them), since Discord opens no thread inside
// another. created reports which.
func (b *Bot) albumThread(channelID, messageID, albumName string) (threadID string, created bool, err error) {
	if b.isThread(channelID) {
		return channelID, false, nil
	}

	thread, err := b.startAlbumThread(channelID, messageID, albumName)
	if err != nil {
		return "", false, err
	}

	return thread.ID, true, nil
}

// claimFullAlbumButton lets the first press of a Full-album button inside a
// thread through and turns the rest away, then takes the button off the
// message so nobody presses it again. Outside a thread the new thread does
// this job: Discord refuses a second one on the same message.
func (b *Bot) claimFullAlbumButton(channelID, messageID string) bool {
	if _, pressed := b.pressedButtons.LoadOrStore(messageID, true); pressed {
		return false
	}

	none := []discordgo.MessageComponent{}
	if _, err := b.session.ChannelMessageEditComplex(&discordgo.MessageEdit{
		ID: messageID, Channel: channelID, Components: &none,
	}); err != nil {
		// The button stays, so the claim has to stay to keep turning presses away.
		b.l.Warn("full album: could not remove the button from message %s: %v", messageID, err)

		return true
	}

	b.pressedButtons.Delete(messageID)

	return true
}

// startAlbumThread opens the thread a full-album post goes into, hanging it off
// whichever message the request produced.
func (b *Bot) startAlbumThread(channelID, messageID, albumName string) (*discordgo.Channel, error) {
	return b.session.MessageThreadStartComplex(channelID, messageID, &discordgo.ThreadStart{
		Name:                fmt.Sprintf("Full album: %s", albumName),
		AutoArchiveDuration: 60,
		Type:                discordgo.ChannelTypeGuildPublicThread,
	})
}

// albumRefFrom builds the minimal album identity a full-album post needs — the
// id for the continue button, the name for captions — out of rows already
// fetched, so the name-only entry points need no extra lookup.
func albumRefFrom(name string, cover entity.Image, hasCover bool, imgs []entity.Image) entity.Album {
	album := entity.Album{Name: name}
	switch {
	case len(imgs) > 0:
		album.ID = imgs[0].AlbumID
	case hasCover:
		album.ID = cover.AlbumID
	}
	return album
}

// fullAlbumPageSizeFallback is used when FULL_ALBUM_PAGE_SIZE is misconfigured
// (below 1), which would otherwise make a page hold nothing and the continue
// button never advance.
const fullAlbumPageSizeFallback = 100

// fullAlbumPaging resolves the configured page threshold and size.
// paged is false when the album is small enough to post in one go.
func (b *Bot) fullAlbumPaging(total int) (pageSize int, paged bool) {
	threshold := b.cfg.Discord.FullAlbumPageThreshold
	if threshold <= 0 || total <= threshold {
		return total, false
	}
	pageSize = b.cfg.Discord.FullAlbumPageSize
	if pageSize < 1 {
		b.l.Warn("full_album: FULL_ALBUM_PAGE_SIZE=%d is invalid, using %d", pageSize, fullAlbumPageSizeFallback)
		pageSize = fullAlbumPageSizeFallback
	}
	return pageSize, true
}

// sendFullAlbumPage posts album images into channelID starting at offset (an
// index into imgs, which holds the album's non-cover images in a stable order).
//
// Every image that downloads and fits within Discord's per-message limit is
// posted — the pool is packed sequentially into as many messages as it takes,
// rather than selecting a subset of it. Only a file too large to share a message
// with nothing else is skipped, and those are named in a trailing notice.
//
// Albums above the configured threshold stop after one page and close with a
// button that resumes here at the next offset, so a thousand-image album does
// not dump a thousand images into one thread unasked.
//
// Returns how many images this page posted and how many the album still has
// waiting, so the caller can report the page rather than the whole album.
func (b *Bot) sendFullAlbumPage(
	ctx context.Context,
	channelID string,
	album entity.Album,
	cover entity.Image,
	hasCover bool,
	imgs []entity.Image,
	offset int,
) (sent, remaining int) {
	if offset < 0 || offset > len(imgs) {
		b.l.Error(fmt.Errorf("sendFullAlbumPage %q: offset %d out of range (have %d images)", album.Name, offset, len(imgs)))
		return 0, 0
	}

	pageSize, paged := b.fullAlbumPaging(len(imgs))
	// Resolved once per page: every message here goes to the same channel, so
	// the budget cannot change mid-page.
	budget := b.uploadLimit(channelID)
	end := offset + pageSize
	if end > len(imgs) {
		end = len(imgs)
	}

	var oversized []fileEntry

	// The cover leads the album, so it belongs to the first page only. It goes
	// through the same budget check as everything else: it used to be handed
	// straight to Discord, so an oversized cover produced a 40005 rejection
	// rather than a line in the skipped-files notice.
	if hasCover && offset == 0 {
		b.vlog("full_album %q: sending cover", album.Name)
		cover.IsCover = true
		pool, err := b.downloadPool(ctx, []entity.Image{cover})
		switch {
		case err != nil:
			b.l.Error(fmt.Errorf("sendFullAlbumPage cover %q: %w", album.Name, err))
		case pool[0].size() > budget:
			oversized = append(oversized, pool[0])
		default:
			b.channelSendFiles(channelID, album.Name+" — Cover", albumLabel(album), pool)
		}
	}

	// Download in pool-sized windows to bound memory, but post every window in
	// full: chunkOrdered splits it across as many messages as needed.
	for start := offset; start < end; start += albumPoolSize {
		stop := start + albumPoolSize
		if stop > end {
			stop = end
		}
		b.vlog("full_album %q: downloading images %d–%d of %d", album.Name, start+1, stop, len(imgs))
		pool, err := b.downloadPool(ctx, imgs[start:stop])
		if err != nil {
			b.l.Error(fmt.Errorf("sendFullAlbumPage window %d–%d %q: %w", start+1, stop, album.Name, err))
			continue
		}
		chunks, tooBig := chunkOrdered(b.l, pool, albumBatchSize, budget)
		oversized = append(oversized, tooBig...)
		for _, chunk := range chunks {
			b.channelSendFiles(channelID, "", albumLabel(album), chunk)
			sent += len(chunk)
		}
	}
	b.vlog("full_album %q: posted %d image(s) from offset %d (%d skipped as oversized)",
		album.Name, sent, offset, len(oversized))

	if len(oversized) > 0 {
		if _, err := b.session.ChannelMessageSend(channelID, oversizedNotice(oversized, budget)); err != nil {
			b.l.Error(fmt.Errorf("sendFullAlbumPage oversized notice %q: %w", album.Name, err))
		}
	}

	remaining = len(imgs) - end
	if paged && remaining > 0 {
		content := fmt.Sprintf("Posted %d of %d images. %d left.", end, len(imgs), remaining)
		if b.channelSendPlain(channelID, content, albumLabel(album), nil, fullAlbumMoreButtonRow(album.ID, end, remaining)) == nil {
			b.l.Error(fmt.Errorf("sendFullAlbumPage %q: failed to post the continue button at offset %d", album.Name, end))
		}
	}
	return sent, remaining
}

// fullAlbumSummary words the "done" reply for a full-album post. A paged album
// has only posted its first page, so reporting the album's total would claim
// more than actually went out.
func fullAlbumSummary(albumName, threadID string, sent, remaining int) string {
	if remaining > 0 {
		return fmt.Sprintf("Full album **%s** — %d images posted in <#%s>, %d more behind the button there.",
			albumName, sent, threadID, remaining)
	}
	return fmt.Sprintf("Full album **%s** — %d images posted in <#%s>.", albumName, sent, threadID)
}

// oversizedNotice renders the "these files were skipped" message. Sizes are
// included because the fix is on the reader's side — they have to go shrink or
// fetch the file themselves.
func oversizedNotice(oversized []fileEntry, budget int) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "⚠️ Skipped %d file(s) too large for Discord (limit %s):",
		len(oversized), humanBytes(budget))
	for _, fe := range oversized {
		fmt.Fprintf(&sb, "\n• `%s` — %s", fe.name, humanBytes(fe.size()))
	}
	return sb.String()
}
