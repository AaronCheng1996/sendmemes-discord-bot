// Reaction feedback: a reaction on a post that shows an album rates the album.
// Which posts show one, and which reactions count, is the ratings use case's
// business.

package discord

import (
	"context"
	"fmt"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
	"github.com/bwmarrin/discordgo"
)

// handleReactionAdd is called whenever any user adds a reaction to any message.
func (b *Bot) handleReactionAdd(s *discordgo.Session, r *discordgo.MessageReactionAdd) {
	if r.UserID == s.State.User.ID {
		return // ignore the bot's own reactions
	}

	albumID, counted, err := b.ratingsUC.React(context.Background(), entity.Reaction{
		ChannelID: r.ChannelID,
		MessageID: r.MessageID,
		EmojiName: r.Emoji.Name,
		EmojiID:   r.Emoji.ID,
	})
	if err != nil {
		b.l.Error(fmt.Errorf("handleReactionAdd message=%s: %w", r.MessageID, err))
		return
	}
	if counted {
		b.vlog("reaction feedback: userID=%s emoji=%s albumID=%d messageID=%s",
			r.UserID, r.Emoji.Name, albumID, r.MessageID)
	}
}

// trackScheduledMsg records that a scheduled post shows albumID, so reactions
// on it rate the album, now and after a restart.
func (b *Bot) trackScheduledMsg(ctx context.Context, msgID string, albumID int) {
	if err := b.ratingsUC.Track(ctx, msgID, albumID); err != nil {
		b.l.Error(fmt.Errorf("trackScheduledMsg message=%s album=%d: %w", msgID, albumID, err))
	}
}
