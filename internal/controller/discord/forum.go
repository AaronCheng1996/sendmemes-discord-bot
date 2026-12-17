// Forum and media channels. Discord takes no message in one, only a post: a
// thread opened together with its first message. An album sent to such a
// channel becomes a post named after the album and tagged with the forum's
// tags that are named after the album's folders, and whatever follows the
// first message goes into that post.

package discord

import (
	"errors"
	"fmt"
	"strings"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
	"github.com/bwmarrin/discordgo"
)

const (
	// forumPostNameMax is Discord's limit on a thread name.
	forumPostNameMax = 100
	// forumPostTagMax is how many tags Discord lets one post carry.
	forumPostTagMax = 5
)

var (
	errNoSession = errors.New("discord session is not available")
	// errForumNeedsTag means the forum demands a tag on every post and none
	// of its tags is named after one of the album's folders.
	errForumNeedsTag = errors.New("the forum requires a tag on every post")
)

// isForumType reports whether channels of type t take posts instead of
// messages.
func isForumType(t discordgo.ChannelType) bool {
	return t == discordgo.ChannelTypeGuildForum || t == discordgo.ChannelTypeGuildMedia
}

// lookupChannel returns channelID from the gateway cache, asking Discord when
// the cache has not seen it (an archived thread, for one). Discord's error is
// returned as is, so restErrorCode can tell a deleted channel apart.
func (b *Bot) lookupChannel(channelID string) (*discordgo.Channel, error) {
	if b.session == nil {
		return nil, errNoSession
	}

	if b.session.State != nil {
		if ch, err := b.session.State.Channel(channelID); err == nil {
			return ch, nil
		}
	}

	return b.session.Channel(channelID)
}

// forumChannel returns channelID when it is a forum or media channel.
func (b *Bot) forumChannel(channelID string) (*discordgo.Channel, bool) {
	ch, err := b.lookupChannel(channelID)
	if err != nil || ch == nil || !isForumType(ch.Type) {
		return nil, false
	}

	return ch, true
}

// isForum reports whether channelID is a forum or media channel.
func (b *Bot) isForum(channelID string) bool {
	_, ok := b.forumChannel(channelID)

	return ok
}

// isThread reports whether channelID is a thread, a forum post included.
func (b *Bot) isThread(channelID string) bool {
	ch, err := b.lookupChannel(channelID)

	return err == nil && ch != nil && ch.IsThread()
}

// botChannelPermissions returns the bot's permissions in channelID, computed
// from the gateway cache.
func (b *Bot) botChannelPermissions(channelID string) (int64, error) {
	if b.session == nil || b.session.State == nil || b.session.State.User == nil {
		return 0, errNoSession
	}

	return b.session.State.UserChannelPermissions(b.session.State.User.ID, channelID)
}

// canManageThreads reports whether the bot may apply a forum's moderated tags.
func (b *Bot) canManageThreads(channelID string) bool {
	perms, err := b.botChannelPermissions(channelID)
	if err != nil {
		return false
	}

	return perms&(discordgo.PermissionManageThreads|discordgo.PermissionAdministrator) != 0
}

// forumPostName names an album's post: the album's name, cut to what Discord
// accepts.
func forumPostName(album *entity.Album) string {
	name := strings.TrimSpace(album.Name)
	if name == "" {
		name = fmt.Sprintf("Album #%d", album.ID)
	}

	return clampRunes(name, forumPostNameMax)
}

// albumFolders lists the folders an album sits in, root first and its own
// folder last. An album no sync has walked yet has only its name to go by.
func albumFolders(album *entity.Album) []string {
	path := strings.Trim(strings.TrimSpace(album.SourcePath), "/")
	if path == "" {
		path = album.Name
	}

	var folders []string

	for _, seg := range strings.Split(path, "/") {
		if seg = strings.TrimSpace(seg); seg != "" {
			folders = append(folders, seg)
		}
	}

	return folders
}

// forumTagsFor picks the tags an album's post gets: every one of the forum's
// tags named after a folder on the album's path, compared without regard to
// case, root first and at most forumPostTagMax of them. The album's own folder
// counts, so a tag can name a single album. A moderated tag is skipped unless
// the bot may manage threads, because Discord refuses the whole post over one
// tag it may not apply.
func forumTagsFor(tags []discordgo.ForumTag, folders []string, canModerate bool) []string {
	picked := make([]string, 0, forumPostTagMax)
	seen := make(map[string]bool)

	for _, folder := range folders {
		for i := range tags {
			tag := &tags[i]
			if seen[tag.ID] || (tag.Moderated && !canModerate) {
				continue
			}

			if strings.EqualFold(strings.TrimSpace(tag.Name), folder) {
				picked = append(picked, tag.ID)
				seen[tag.ID] = true

				if len(picked) == forumPostTagMax {
					return picked
				}
			}
		}
	}

	return picked
}

// postTags resolves the tags album's post in forum gets, failing when the
// forum demands a tag and none fits: Discord would refuse the post anyway, and
// this way the error says why.
func (b *Bot) postTags(forum *discordgo.Channel, album *entity.Album) ([]string, error) {
	tags := forumTagsFor(forum.AvailableTags, albumFolders(album), b.canManageThreads(forum.ID))
	if len(tags) == 0 && forum.Flags&discordgo.ChannelFlagRequireTag != 0 {
		return nil, fmt.Errorf("%w, and none of its tags is named after a folder of %q (%s)",
			errForumNeedsTag, album.Name, strings.Join(albumFolders(album), "/"))
	}

	return tags, nil
}

// startForumPost opens album's post in forum with payload as its first
// message, shedding attachments on 40005 as sendWithBackoff does. The returned
// message stands for that first message: Discord gives a post and its starter
// message the same id, and the post is the channel the message lives in.
func (b *Bot) startForumPost(
	forum *discordgo.Channel,
	album *entity.Album,
	entries []fileEntry,
	payload *discordgo.MessageSend,
) (*discordgo.Message, error) {
	if b.session == nil {
		return nil, errNoSession
	}

	tags, err := b.postTags(forum, album)
	if err != nil {
		return nil, err
	}

	start := &discordgo.ThreadStart{Name: forumPostName(album), AppliedTags: tags}
	msg, _, err := b.postWithBackoff("forum "+forum.ID, entries, payload,
		func(p *discordgo.MessageSend) (*discordgo.Message, error) {
			thread, terr := b.session.ForumThreadStartComplex(forum.ID, start, p)
			if terr != nil {
				return nil, terr
			}

			return &discordgo.Message{ID: thread.ID, ChannelID: thread.ID, GuildID: thread.GuildID}, nil
		})

	return msg, err
}
