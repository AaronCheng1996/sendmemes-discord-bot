// The slash front end of the command table: Discord's command definitions are
// built from it, and an interaction is parsed into the same invocation a !
// message would be. Button presses on the bot's own posts are routed here too.

package discord

import (
	"context"
	"fmt"
	"strconv"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
	"github.com/bwmarrin/discordgo"
)

// slashCommands builds Discord's definitions of every command that has a
// slash form.
func slashCommands() []*discordgo.ApplicationCommand {
	var out []*discordgo.ApplicationCommand

	for _, c := range commands() {
		if c.PrefixOnly {
			continue
		}

		def := &discordgo.ApplicationCommand{Name: c.Name, Description: c.Description}
		if len(c.Subcommands) > 0 {
			for _, sub := range c.Subcommands {
				def.Options = append(def.Options, &discordgo.ApplicationCommandOption{
					Type:        discordgo.ApplicationCommandOptionSubCommand,
					Name:        sub.Name,
					Description: sub.Description,
					Options:     slashOptions(sub.Options),
				})
			}
		} else {
			def.Options = slashOptions(c.Options)
		}

		out = append(out, def)
	}

	return out
}

// slashOptions turns options into Discord's definitions. Discord wants the
// required ones first, which the table already keeps.
func slashOptions(opts []commandOption) []*discordgo.ApplicationCommandOption {
	out := make([]*discordgo.ApplicationCommandOption, 0, len(opts))

	for _, o := range opts {
		def := &discordgo.ApplicationCommandOption{
			Name: o.Name, Description: o.Description, Required: o.Required,
			Type: discordgo.ApplicationCommandOptionString,
		}

		switch o.Kind {
		case optInteger:
			def.Type = discordgo.ApplicationCommandOptionInteger
		case optChannel:
			def.Type = discordgo.ApplicationCommandOptionChannel
		case optString:
		}

		if o.Choices != nil {
			for _, c := range o.Choices() {
				def.Choices = append(def.Choices, &discordgo.ApplicationCommandOptionChoice{Name: c[0], Value: c[1]})
			}
		}

		out = append(out, def)
	}

	return out
}

func (b *Bot) handleReady(s *discordgo.Session, r *discordgo.Ready) {
	b.l.Info("discord bot ready: user %s", r.User.Username)
	if b.cfg.Discord.ApplicationID == "" {
		b.l.Info("DISCORD_APPLICATION_ID not set, skipping slash command registration")
		return
	}
	registered, err := s.ApplicationCommandBulkOverwrite(
		b.cfg.Discord.ApplicationID, b.cfg.Discord.GuildID, slashCommands(),
	)
	if err != nil {
		b.l.Error(fmt.Errorf("discord BulkOverwrite commands: %w", err))
		return
	}
	for _, cmd := range registered {
		b.l.Info("registered slash command /%s", cmd.Name)
	}
}

func (b *Bot) handleInteractionCreate(s *discordgo.Session, i *discordgo.InteractionCreate) {
	switch i.Type {
	case discordgo.InteractionApplicationCommand:
		b.handleApplicationCommand(s, i)
	case discordgo.InteractionMessageComponent:
		b.handleMessageComponent(s, i)
	}
}

// handleApplicationCommand runs the table's command for a slash interaction.
func (b *Bot) handleApplicationCommand(s *discordgo.Session, i *discordgo.InteractionCreate) {
	data := i.ApplicationCommandData()

	cmd, ok := findCommand(commands(), data.Name)
	if !ok || cmd.PrefixOnly {
		return
	}

	opts := data.Options
	if len(cmd.Subcommands) > 0 {
		if len(opts) == 0 {
			return
		}

		sub, found := findCommand(cmd.Subcommands, opts[0].Name)
		if !found {
			return
		}

		cmd, opts = sub, opts[0].Options
	}

	inv := &invocation{
		ctx:       context.Background(),
		channelID: i.ChannelID,
		guildID:   b.guildIDFromInteraction(i),
		user:      interactionUser(i),
		args:      slashArgs(opts),
		reply:     &interactionReplier{b: b, s: s, i: i},
	}

	b.vlog("/%s received from %s", data.Name, inv.user)
	b.deferInteraction(s, i)

	if cmd.Manage && (i.Member == nil || !canManage(i.Member.Permissions)) {
		inv.reply.Text("You need Manage Channels permission for that.")
		return
	}

	go cmd.Run(b, inv)
}

// slashArgs reads an interaction's option values as strings, the form a !
// message gives them in.
func slashArgs(opts []*discordgo.ApplicationCommandInteractionDataOption) map[string]string {
	args := make(map[string]string, len(opts))

	for _, o := range opts {
		switch o.Type {
		case discordgo.ApplicationCommandOptionInteger:
			args[o.Name] = strconv.FormatInt(o.IntValue(), 10)
		case discordgo.ApplicationCommandOptionString:
			args[o.Name] = o.StringValue()
		default:
			args[o.Name] = fmt.Sprintf("%v", o.Value)
		}
	}

	return args
}

// interactionReplier answers a slash command by editing its deferred response.
type interactionReplier struct {
	b *Bot
	s *discordgo.Session
	i *discordgo.InteractionCreate
}

func (r *interactionReplier) Text(content string) { r.b.editInteractionContent(r.s, r.i, content) }

func (r *interactionReplier) Files(caption string, files []fileEntry) {
	r.b.editInteractionFiles(r.s, r.i, caption, files)
}

func (r *interactionReplier) Embed(embed *discordgo.MessageEmbed) {
	r.b.editInteractionEmbed(r.s, r.i, embed)
}

// Anchor is the deferred response itself, which already exists.
func (r *interactionReplier) Anchor(string) (channelID, messageID string, err error) {
	msg, err := r.s.InteractionResponse(r.i.Interaction)
	if err != nil {
		return "", "", fmt.Errorf("InteractionResponse: %w", err)
	}

	return msg.ChannelID, msg.ID, nil
}

// handleMessageComponent routes button/select interactions. Currently only the
// "Full album" button (attached to random scheduled posts) is handled.
func (b *Bot) handleMessageComponent(s *discordgo.Session, i *discordgo.InteractionCreate) {
	customID := i.MessageComponentData().CustomID
	if albumID, ok := parseFullAlbumCustomID(customID); ok {
		b.cmdFullAlbumButton(s, i, albumID)
		return
	}
	if albumID, offset, ok := parseFullAlbumMoreCustomID(customID); ok {
		b.cmdFullAlbumMore(s, i, albumID, offset)
	}
}

// cmdFullAlbumButton posts the whole album behind a random post into a thread.
// Anyone may press the button; the presser gets an ephemeral progress reply. If
// a thread already exists on the message (someone pressed first), it reports
// that instead of posting a duplicate.
func (b *Bot) cmdFullAlbumButton(s *discordgo.Session, i *discordgo.InteractionCreate, albumID int) {
	user := interactionUser(i)
	b.vlog("full-album button pressed by %s: albumID=%d", user, albumID)

	if err := s.InteractionRespond(i.Interaction, &discordgo.InteractionResponse{
		Type: discordgo.InteractionResponseChannelMessageWithSource,
		Data: &discordgo.InteractionResponseData{
			Flags:   discordgo.MessageFlagsEphemeral,
			Content: "Posting full album…",
		},
	}); err != nil {
		b.l.Error(fmt.Errorf("cmdFullAlbumButton ack: %w", err))
		return
	}

	channelID := i.ChannelID
	messageID := i.Message.ID

	go func() {
		ctx := context.Background()

		album, err := b.imagesUC.GetAlbumByID(ctx, albumID)
		if err != nil {
			b.l.Error(fmt.Errorf("cmdFullAlbumButton GetAlbumByID %d: %w", albumID, err))
			b.editInteractionContent(s, i, "Album not found.")
			return
		}
		post, err := b.loadFullAlbum(ctx, album.Name)
		if err != nil {
			b.editInteractionContent(s, i, capitalize(err.Error())+".")
			return
		}

		threadID, created, err := b.albumThread(channelID, messageID, album.Name)
		if err != nil {
			// Most commonly the message already has a thread (someone pressed first).
			b.vlog("cmdFullAlbumButton ThreadStart %q: %v", album.Name, err)
			b.editInteractionContent(s, i, fmt.Sprintf("Full album **%s** has already been posted.", album.Name))
			return
		}
		// Inside a thread — a catalog post, say — no new thread marks the album
		// as posted, so the button itself does: the first press takes it away.
		if !created && !b.claimFullAlbumButton(channelID, messageID) {
			b.editInteractionContent(s, i, fmt.Sprintf("Full album **%s** has already been posted here.", album.Name))

			return
		}

		sent, remaining := b.sendFullAlbumPage(ctx, threadID, album, post.Cover, post.HasCover, post.Images, 0)
		b.editInteractionContent(s, i, fullAlbumSummary(album.Name, threadID, sent, remaining))
		b.vlog("full-album button completed for %s: album=%q total=%d", user, album.Name, post.Total())
	}()
}

// cmdFullAlbumMore posts the next page of a paged full-album thread. Unlike the
// Full-album button it creates no thread: the button it came from already lives
// in one, so the page goes into the same channel.
//
// The album is re-read rather than cached between presses — GetFullAlbum orders
// by id, so an offset stays meaningful across a sync that appends new images.
func (b *Bot) cmdFullAlbumMore(s *discordgo.Session, i *discordgo.InteractionCreate, albumID, offset int) {
	user := interactionUser(i)
	b.vlog("full-album continue pressed by %s: albumID=%d offset=%d", user, albumID, offset)

	if err := s.InteractionRespond(i.Interaction, &discordgo.InteractionResponse{
		Type: discordgo.InteractionResponseChannelMessageWithSource,
		Data: &discordgo.InteractionResponseData{
			Flags:   discordgo.MessageFlagsEphemeral,
			Content: "Posting the next batch…",
		},
	}); err != nil {
		b.l.Error(fmt.Errorf("cmdFullAlbumMore ack: %w", err))
		return
	}

	channelID := i.ChannelID
	// Retire the button that was just pressed so the page cannot be posted twice
	// by a second click. A failure here is not fatal — the worst case is a stale
	// button, and sendFullAlbumPage still bounds the offset.
	if i.Message != nil {
		if _, err := s.ChannelMessageEditComplex(&discordgo.MessageEdit{
			Channel:    channelID,
			ID:         i.Message.ID,
			Components: &[]discordgo.MessageComponent{},
		}); err != nil {
			b.vlog("cmdFullAlbumMore: could not clear the pressed button: %v", err)
		}
	}

	go func() {
		ctx := context.Background()

		album, err := b.imagesUC.GetAlbumByID(ctx, albumID)
		if err != nil {
			b.l.Error(fmt.Errorf("cmdFullAlbumMore GetAlbumByID %d: %w", albumID, err))
			b.editInteractionContent(s, i, "Album not found.")
			return
		}
		imgs, err := b.imagesUC.GetFullAlbum(ctx, album.Name)
		if err != nil {
			b.l.Error(fmt.Errorf("cmdFullAlbumMore GetFullAlbum %q: %w", album.Name, err))
			b.editInteractionContent(s, i, fmt.Sprintf("Album **%s** not found.", album.Name))
			return
		}
		if offset >= len(imgs) {
			b.editInteractionContent(s, i, fmt.Sprintf("Album **%s** has nothing left to post.", album.Name))
			return
		}

		sent, remaining := b.sendFullAlbumPage(ctx, channelID, album, entity.Image{}, false, imgs, offset)
		if remaining > 0 {
			b.editInteractionContent(s, i,
				fmt.Sprintf("Posted %d more from **%s** — %d still left.", sent, album.Name, remaining))
		} else {
			b.editInteractionContent(s, i,
				fmt.Sprintf("Posted the last %d images of **%s**.", sent, album.Name))
		}
		b.vlog("full-album continue completed for %s: album=%q offset=%d", user, album.Name, offset)
	}()
}

func (b *Bot) guildIDFromInteraction(i *discordgo.InteractionCreate) string {
	if i.GuildID != "" {
		return i.GuildID
	}
	if b.cfg.Discord.GuildID != "" {
		return b.cfg.Discord.GuildID
	}
	return ""
}
