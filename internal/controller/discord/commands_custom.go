// Commands added from the dashboard. Each becomes an entry of the command
// table at run time, so both front ends parse and permission-check it like
// one of the bot's own; running it asks the command's service what to say.

package discord

import (
	"context"
	"fmt"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
	"github.com/bwmarrin/discordgo"
)

// customInputOption names a custom command's one argument.
const customInputOption = "input"

// CommandNames lists the bot's own command names, which a custom command may
// not take.
func CommandNames() []string {
	list := commands()
	out := make([]string, 0, len(list))

	for _, c := range list {
		out = append(out, c.Name)
	}

	return out
}

// customCommand turns a dashboard command into a table entry.
func customCommand(cc *entity.CustomCommand) command {
	cmd := command{Name: cc.Name, Description: cc.Description, Manage: cc.Manage}
	if cc.Input != "" {
		cmd.Options = []commandOption{{
			Name: customInputOption, Description: cc.Input, Kind: optString,
			Required: cc.InputRequired, Rest: true,
		}}
	}

	def := *cc
	cmd.Run = func(b *Bot, inv *invocation) { b.runCustom(&def, inv) }

	return cmd
}

// lookupCommand finds name among the bot's own commands, then the
// dashboard's.
func (b *Bot) lookupCommand(ctx context.Context, name string) (command, bool) {
	if cmd, ok := findCommand(commands(), name); ok {
		return cmd, true
	}

	if b.commandsUC == nil {
		return command{}, false
	}

	cc, ok, err := b.commandsUC.Find(ctx, name)
	if err != nil {
		b.l.Error(fmt.Errorf("custom commands: %w", err))
		return command{}, false
	}

	if !ok {
		return command{}, false
	}

	return customCommand(&cc), true
}

// runCustom asks a custom command's service what to say, and says it. The
// reason a call failed goes to the log and the dashboard, not the channel.
func (b *Bot) runCustom(cc *entity.CustomCommand, inv *invocation) {
	reply, err := b.commandsUC.Invoke(inv.ctx, cc, &entity.CommandCall{
		Input:     inv.str(customInputOption),
		User:      entity.CommandUser{ID: inv.userID, Name: inv.user},
		GuildID:   inv.guildID,
		ChannelID: inv.channelID,
		Via:       inv.via,
	})
	if err != nil {
		b.l.Warn("custom command /%s: %v", cc.Name, err)
		inv.reply.Text("`" + cc.Name + "` could not get an answer right now.")

		return
	}

	if reply.Content == "" {
		reply.Content = "Done."
	}

	inv.reply.Text(reply.Content)
}

// registerCommands tells Discord every command with a slash form: the bot's
// own, then the dashboard's. When the dashboard's cannot be read, onStart
// registers the bot's own anyway (it is connecting, and they must work);
// otherwise the registration is left as it is.
func (b *Bot) registerCommands(s *discordgo.Session, onStart bool) {
	b.registerMu.Lock()
	defer b.registerMu.Unlock()

	list := commands()

	if b.commandsUC != nil {
		custom, err := b.commandsUC.Enabled(context.Background())
		if err != nil {
			b.l.Error(fmt.Errorf("discord: reading custom commands: %w", err))

			if !onStart {
				return
			}
		}

		for i := range custom {
			list = append(list, customCommand(&custom[i]))
		}
	}

	registered, err := s.ApplicationCommandBulkOverwrite(b.cfg.Discord.ApplicationID, b.cfg.Discord.GuildID, slashCommands(list))
	if err != nil {
		b.l.Error(fmt.Errorf("discord BulkOverwrite commands: %w", err))
		return
	}

	if !onStart {
		b.l.Info("re-registered %d slash commands", len(registered))
		return
	}

	for _, cmd := range registered {
		b.l.Info("registered slash command /%s", cmd.Name)
	}
}

// ReloadCommands re-registers the slash commands after a dashboard edit.
// Before the bot is connected it does nothing: connecting registers them.
func (b *Bot) ReloadCommands() {
	if b.cfg.Discord.ApplicationID == "" || !b.ready.Load() {
		return
	}

	b.registerCommands(b.session, false)
}

// respondGone answers a slash command Discord still lists but the bot no
// longer has (deleted on the dashboard, say), so the user is not left with
// "The application did not respond".
func (b *Bot) respondGone(s *discordgo.Session, i *discordgo.InteractionCreate) {
	if err := s.InteractionRespond(i.Interaction, &discordgo.InteractionResponse{
		Type: discordgo.InteractionResponseChannelMessageWithSource,
		Data: &discordgo.InteractionResponseData{
			Content: "That command is no longer available.",
			Flags:   discordgo.MessageFlagsEphemeral,
		},
	}); err != nil {
		b.l.Error(fmt.Errorf("respondGone: %w", err))
	}
}
