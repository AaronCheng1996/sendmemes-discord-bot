// The channel send path: materialising fileEntry values into attachments
// at the moment of sending, retrying with fewer of them when Discord answers
// 40005 (sendWithBackoff), and telling the channel when a send failed.

package discord

import (
	"bytes"
	"errors"
	"fmt"
	"time"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
	"github.com/bwmarrin/discordgo"
)

// sendFailureNoticeInterval is the minimum gap between failure notices in
// one channel. A full-album post is dozens of messages and whatever breaks
// one usually breaks the rest, so an unthrottled notice would turn a failed
// post into a second, louder failure.
const sendFailureNoticeInterval = 30 * time.Second

// entriesToFiles converts fileEntry slice to discordgo.File slice.
func entriesToFiles(entries []fileEntry) []*discordgo.File {
	files := make([]*discordgo.File, 0, len(entries))
	for _, fe := range entries {
		files = append(files, &discordgo.File{
			Name:   fe.name,
			Reader: bytes.NewReader(fe.data),
		})
	}
	return files
}

// restErrorCode returns Discord's numeric error code from err, or 0 when err
// did not come from the Discord API.
func restErrorCode(err error) int {
	var restErr *discordgo.RESTError
	if errors.As(err, &restErr) && restErr.Message != nil {
		return restErr.Message.Code
	}
	return 0
}

// sendFailureNotice words a failed send for the channel it failed in. 40005
// gets its own text because it is both the most common failure and the only one
// the operator can act on directly: the configured budget is above what this
// server actually accepts.
func sendFailureNotice(what string, files []fileEntry, err error, budget int) string {
	subject := "This post"
	if what != "" {
		subject = what
	}
	if restErrorCode(err) == discordgo.ErrCodeRequestEntityTooLarge {
		// Reaching here means the backoff already shed the batch down to one
		// file and Discord still refused it, so naming that file is the useful
		// thing to say.
		if len(files) == 1 {
			return fmt.Sprintf(
				"⚠️ %s — Discord refused `%s` (%s) on its own. The bot is allowing %s per message, "+
					"which is above what this server accepts: lower `DISCORD_UPLOAD_LIMIT_MB`.",
				subject, files[0].name, humanBytes(files[0].size()), humanBytes(budget))
		}
		return fmt.Sprintf(
			"⚠️ %s — Discord rejected %d attachment(s) as too large. The bot is allowing %s per message; "+
				"lower `DISCORD_UPLOAD_LIMIT_MB`.",
			subject, len(files), humanBytes(budget))
	}
	return fmt.Sprintf("⚠️ %s — could not be posted (see the server logs for details).", subject)
}

// albumLabel identifies an album in a channel message. The id is included
// because album names are not unique enough to search the dashboard by.
func albumLabel(album entity.Album) string {
	return fmt.Sprintf("**%s** (album #%d)", album.Name, album.ID)
}

// reportDeliveryFailure explains in the channel why an album produced no post.
// This path used to say "Failed to download images." for both causes, which was
// wrong for the commoner one — the images downloaded fine, they just did not
// fit — and named neither the album nor the size involved.
func (b *Bot) reportDeliveryFailure(channelID string, album entity.Album, err error) {
	b.l.Error(fmt.Errorf("deliver %q: %w", album.Name, err))

	if b.isForum(channelID) {
		// A forum takes posts, not messages: there is nowhere to say it.
		return
	}
	var text string
	if errors.Is(err, errNothingFits) {
		text = fmt.Sprintf(
			"⚠️ %s — every image in it is larger than the %s this channel allows, so nothing could be posted.",
			albumLabel(album), humanBytes(b.uploadLimit(channelID)))
	} else {
		text = fmt.Sprintf("⚠️ %s — the images could not be downloaded (see the server logs).", albumLabel(album))
	}
	if _, sendErr := b.session.ChannelMessageSend(channelID, text); sendErr != nil {
		b.l.Error(fmt.Errorf("reportDeliveryFailure %q: %w", album.Name, sendErr))
	}
}

// noteSendFailure logs a failed send and says so in the channel, at most once
// per sendFailureNoticeInterval there.
//
// Logging alone is not enough: a send that fails quietly is indistinguishable
// from an album that had nothing to post, which is how an over-budget batch
// went unnoticed for a year.
func (b *Bot) noteSendFailure(channelID, what string, files []fileEntry, err error) {
	b.l.Error(fmt.Errorf("send to %s (%s): %w", channelID, what, err))

	if b.isForum(channelID) || !b.claimFailureNotice(channelID) {
		return
	}
	notice := sendFailureNotice(what, files, err, b.uploadLimit(channelID))
	if _, sendErr := b.session.ChannelMessageSend(channelID, notice); sendErr != nil {
		// Nothing further to try: a channel that refuses a plain text message
		// will not accept an explanation of why it refused the last one.
		b.l.Error(fmt.Errorf("could not post the failure notice to %s: %w", channelID, sendErr))
	}
}

// claimFailureNotice reports whether channelID is due another failure notice,
// recording the attempt when it is.
func (b *Bot) claimFailureNotice(channelID string) bool {
	b.noticeMu.Lock()
	defer b.noticeMu.Unlock()
	if last, ok := b.lastNotice[channelID]; ok && time.Since(last) < sendFailureNoticeInterval {
		return false
	}
	if b.lastNotice == nil {
		b.lastNotice = make(map[string]time.Time)
	}
	b.lastNotice[channelID] = time.Now()
	return true
}

// sendWithBackoff posts payload, shedding half its attachments and retrying
// whenever Discord rejects the request as too large.
//
// The configured budget is a guess at a number Discord never states outright:
// account tier, boost level and per-server policy all move it, and it can
// change under a running bot. A 40005 is the only authoritative reading of the
// real limit, so a rejection drops half the batch and tries again rather than
// throwing the whole post away. Attachments are rebuilt from their entries on
// every attempt because the failed request consumed the previous readers.
//
// what names the subject for the failure notice; empty is allowed.
func (b *Bot) sendWithBackoff(channelID, what string, entries []fileEntry, payload *discordgo.MessageSend) *discordgo.Message {
	msg, last, err := b.postWithBackoff("channel "+channelID, entries, payload,
		func(p *discordgo.MessageSend) (*discordgo.Message, error) {
			return b.session.ChannelMessageSendComplex(channelID, p)
		})
	if err != nil {
		b.noteSendFailure(channelID, what, last, err)

		return nil
	}

	return msg
}

// postWithBackoff is the retry loop behind sendWithBackoff and a forum post's
// first message: it calls send with entries attached, and halves them each
// time Discord answers 40005. On failure it returns the entries the last
// attempt carried, which is what a failure notice should name.
func (b *Bot) postWithBackoff(
	where string,
	entries []fileEntry,
	payload *discordgo.MessageSend,
	send func(*discordgo.MessageSend) (*discordgo.Message, error),
) (*discordgo.Message, []fileEntry, error) {
	for {
		payload.Files = entriesToFiles(entries)

		msg, err := send(payload)
		if err == nil {
			return msg, entries, nil
		}
		// Keep the first attachment: an embed's attachment:// image points at it.
		if restErrorCode(err) != discordgo.ErrCodeRequestEntityTooLarge || len(entries) <= 1 {
			return nil, entries, err
		}

		entries = entries[:len(entries)/2]
		b.l.Warn("%s rejected the message as too large, retrying with %d attachment(s)", where, len(entries))
	}
}

// channelSendFiles sends file attachments to a channel with an optional bold
// caption. Failures are reported by sendWithBackoff, so there is nothing for a
// caller to inspect.
func (b *Bot) channelSendFiles(channelID, caption, what string, files []fileEntry) {
	if len(files) == 0 {
		return
	}
	payload := &discordgo.MessageSend{}
	if caption != "" {
		payload.Content = "**" + caption + "**"
	}
	b.sendWithBackoff(channelID, what, files, payload)
}

// humanBytes renders a byte count as MB/KB for a Discord message.
func humanBytes(n int) string {
	switch {
	case n >= 1024*1024:
		return fmt.Sprintf("%.1f MB", float64(n)/(1024*1024))
	case n >= 1024:
		return fmt.Sprintf("%.1f KB", float64(n)/1024)
	default:
		return fmt.Sprintf("%d B", n)
	}
}
