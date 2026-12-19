// The ! front end of the command table: "!album Cats" runs the same command as
// "/album name:Cats", answering with plain channel messages.

package discord

import (
	"context"
	"fmt"
	"strings"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
	"github.com/bwmarrin/discordgo"
)

// commandPrefix starts a message the bot treats as a command.
const commandPrefix = "!"

func (b *Bot) handleMessageCreate(s *discordgo.Session, m *discordgo.MessageCreate) {
	if m.Author == nil || m.Author.ID == s.State.User.ID {
		return
	}

	content := strings.TrimSpace(m.Content)
	if !strings.HasPrefix(content, commandPrefix) {
		return
	}

	name, rest, _ := strings.Cut(strings.TrimPrefix(content, commandPrefix), " ")

	cmd, ok := b.lookupCommand(context.Background(), strings.ToLower(strings.TrimSpace(name)))
	if !ok || cmd.SlashOnly {
		return
	}

	usage := commandPrefix + cmd.Name
	rest = strings.TrimSpace(rest)

	if len(cmd.Subcommands) > 0 {
		subName, subRest, _ := strings.Cut(rest, " ")
		if subName == "" {
			subName = cmd.DefaultSub
		}

		sub, found := findCommand(cmd.Subcommands, strings.ToLower(subName))
		if !found {
			_, _ = s.ChannelMessageSend(m.ChannelID, "Usage: `"+subcommandUsage(cmd)+"`")
			return
		}

		cmd, rest, usage = sub, strings.TrimSpace(subRest), usage+" "+sub.Name
	}

	args, ok := parsePrefixArgs(cmd.Options, rest)
	if !ok {
		_, _ = s.ChannelMessageSend(m.ChannelID, "Usage: `"+usage+optionUsage(cmd.Options)+"`")
		return
	}

	if cmd.Manage && !b.messageAuthorCanManage(s, m) {
		_, _ = s.ChannelMessageSend(m.ChannelID, "You need Manage Channels permission for that.")
		return
	}

	inv := &invocation{
		ctx:       context.Background(),
		channelID: m.ChannelID,
		guildID:   m.GuildID,
		user:      m.Author.Username,
		userID:    m.Author.ID,
		via:       entity.CommandViaPrefix,
		args:      args,
		reply:     &channelReplier{b: b, s: s, channelID: m.ChannelID},
	}

	b.vlog("!%s received in channel %s from %s", cmd.Name, m.ChannelID, inv.user)

	go cmd.Run(b, inv)
}

// parsePrefixArgs reads opts off rest in order: one word each, except a Rest
// option, which takes the remainder. ok is false when a required option is
// missing.
func parsePrefixArgs(opts []commandOption, rest string) (args map[string]string, ok bool) {
	args = map[string]string{}

	for _, o := range opts {
		rest = strings.TrimSpace(rest)

		var val string
		if o.Rest {
			val, rest = rest, ""
		} else {
			val, rest, _ = strings.Cut(rest, " ")
		}

		if val == "" && o.Required {
			return nil, false
		}

		args[o.Name] = val
	}

	return args, true
}

// optionUsage renders opts for a usage line: " <name> [optional]".
func optionUsage(opts []commandOption) string {
	var sb strings.Builder

	for _, o := range opts {
		label := o.Name
		if o.Choices != nil {
			vals := make([]string, 0)
			for _, c := range o.Choices() {
				vals = append(vals, c[1])
			}

			label = strings.Join(vals, "|")
		}

		if o.Required {
			fmt.Fprintf(&sb, " <%s>", label)
		} else {
			fmt.Fprintf(&sb, " [%s]", label)
		}
	}

	return sb.String()
}

// subcommandUsage renders a command's subcommands for a usage line.
func subcommandUsage(cmd command) string {
	parts := make([]string, len(cmd.Subcommands))
	for i, sub := range cmd.Subcommands {
		parts[i] = sub.Name + optionUsage(sub.Options)
	}

	return commandPrefix + cmd.Name + " " + strings.Join(parts, " | ")
}

func (b *Bot) messageAuthorCanManage(s *discordgo.Session, m *discordgo.MessageCreate) bool {
	perms, err := s.State.UserChannelPermissions(m.Author.ID, m.ChannelID)
	if err != nil {
		if perms, err = s.UserChannelPermissions(m.Author.ID, m.ChannelID); err != nil {
			return false
		}
	}

	return canManage(perms)
}

// channelReplier answers a ! command with channel messages. Once Anchor has
// posted a placeholder, Text edits it rather than adding another message.
type channelReplier struct {
	b         *Bot
	s         *discordgo.Session
	channelID string
	anchorID  string
}

// Text never pings: a reply can carry text the bot did not write (an album
// name, a custom command's answer), and "@everyone" in it must stay text.
func (r *channelReplier) Text(content string) {
	if r.anchorID != "" {
		edit := discordgo.NewMessageEdit(r.channelID, r.anchorID).SetContent(content)
		edit.AllowedMentions = noMentions()

		if _, err := r.s.ChannelMessageEditComplex(edit); err == nil {
			return
		}
	}

	if _, err := r.s.ChannelMessageSendComplex(r.channelID, &discordgo.MessageSend{
		Content: content, AllowedMentions: noMentions(),
	}); err != nil {
		r.b.l.Error(fmt.Errorf("command reply: %w", err))
	}
}

func (r *channelReplier) Files(caption string, files []fileEntry) {
	what := caption
	if what == "" {
		what = "the requested image"
	}

	r.b.channelSendFiles(r.channelID, caption, what, files)
}

func (r *channelReplier) Embed(embed *discordgo.MessageEmbed) {
	if _, err := r.s.ChannelMessageSendEmbed(r.channelID, embed); err != nil {
		r.b.l.Error(fmt.Errorf("command reply embed: %w", err))
	}
}

func (r *channelReplier) Anchor(placeholder string) (channelID, messageID string, err error) {
	msg, err := r.s.ChannelMessageSend(r.channelID, placeholder)
	if err != nil {
		return "", "", fmt.Errorf("post placeholder: %w", err)
	}

	r.anchorID = msg.ID

	return r.channelID, msg.ID, nil
}
