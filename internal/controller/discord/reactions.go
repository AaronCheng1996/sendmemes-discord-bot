// Reaction feedback: a reaction on a tracked scheduled post, or on the first
// message of a catalog post, raises its album's positive_rating.

package discord

import (
	"context"
	"fmt"

	"github.com/bwmarrin/discordgo"
)

// reactMapMaxSize is the maximum number of scheduled-send messages tracked
// for reaction-based feedback.  Oldest entries are evicted when full.
const reactMapMaxSize = 200

// handleReactionAdd is called whenever any user adds a reaction to any message.
// If the message is a tracked scheduled-send, positive_rating is incremented.
func (b *Bot) handleReactionAdd(s *discordgo.Session, r *discordgo.MessageReactionAdd) {
	if r.UserID == s.State.User.ID {
		return // ignore the bot's own reactions
	}
	b.reactMu.RLock()
	albumID, ok := b.reactMap[r.MessageID]
	b.reactMu.RUnlock()

	ctx := context.Background()
	if !ok {
		if albumID, ok = b.catalogAlbumFor(ctx, r.ChannelID, r.MessageID); !ok {
			return
		}
	}
	if err := b.imagesUC.IncrAlbumRating(ctx, albumID); err != nil {
		b.l.Error(fmt.Errorf("handleReactionAdd album=%d: %w", albumID, err))
		return
	}
	b.vlog("reaction feedback: userID=%s emoji=%s albumID=%d messageID=%s",
		r.UserID, r.Emoji.Name, albumID, r.MessageID)
}

// catalogAlbumFor returns the album of the catalog post whose first message is
// messageID. Only a forum post's first message shares its id with the channel
// it is in, so any other reaction is turned away without a query. Unlike the
// scheduled posts above, catalog posts are on record, so their reactions count
// for as long as the post exists.
func (b *Bot) catalogAlbumFor(ctx context.Context, channelID, messageID string) (int, bool) {
	if b.catalogUC == nil || channelID == "" || channelID != messageID {
		return 0, false
	}

	post, found, err := b.catalogUC.PostByThread(ctx, messageID)
	if err != nil {
		b.l.Error(fmt.Errorf("catalogAlbumFor %s: %w", messageID, err))

		return 0, false
	}

	return post.AlbumID, found
}

// trackScheduledMsg registers a Discord message as a scheduled-send so that
// future reactions on it update the associated album's positive_rating.
// Evicts the oldest entry when the map reaches reactMapMaxSize.
func (b *Bot) trackScheduledMsg(msgID string, albumID int) {
	b.reactMu.Lock()
	defer b.reactMu.Unlock()
	if len(b.reactQueue) >= reactMapMaxSize {
		oldest := b.reactQueue[0]
		b.reactQueue = b.reactQueue[1:]
		delete(b.reactMap, oldest)
	}
	b.reactMap[msgID] = albumID
	b.reactQueue = append(b.reactQueue, msgID)
}
