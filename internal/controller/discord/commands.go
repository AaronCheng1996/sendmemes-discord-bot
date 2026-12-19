// The bot's commands, written once. Each one is reachable as a slash command
// (commands_slash.go) and as a ! message (commands_prefix.go); the two front
// ends parse their own input into an invocation and reply through their own
// replier, so a command never knows which one it came from.

package discord

import (
	"context"
	"fmt"
	"strings"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
	"github.com/bwmarrin/discordgo"
)

// optionKind is what an option's value is.
type optionKind int

const (
	optString optionKind = iota
	optInteger
	optChannel
)

// commandOption is one argument of a command. A ! message takes them in this
// order, separated by spaces, except that a Rest option takes what is left of
// the line, spaces included (an album name, say).
type commandOption struct {
	Name        string
	Description string
	Kind        optionKind
	Required    bool
	Rest        bool
	// Choices, when set, lists the values the option accepts as (label,
	// value) pairs. Discord offers them as a menu.
	Choices func() [][2]string
}

// command is one bot command, or one subcommand of a command with
// Subcommands.
type command struct {
	Name        string
	Description string
	Options     []commandOption
	// Subcommands, when set, replace Options and Run: the first word picks
	// one. DefaultSub is used for a ! message that names none.
	Subcommands []command
	DefaultSub  string
	// Manage is set for a command that changes configuration, which needs
	// Manage Channels (or Administrator).
	Manage bool
	// SlashOnly and PrefixOnly keep a command off the other front end.
	SlashOnly, PrefixOnly bool
	Run                   func(b *Bot, inv *invocation)
}

// replier is how a command answers. The slash front end edits its deferred
// interaction response; the ! front end posts to the channel.
type replier interface {
	Text(content string)
	Files(caption string, files []fileEntry)
	Embed(embed *discordgo.MessageEmbed)
	// Anchor returns a message to open a thread on, posting placeholder
	// first if the front end has no message of its own yet. Later replies
	// edit that message.
	Anchor(placeholder string) (channelID, messageID string, err error)
}

// invocation is one run of a command.
type invocation struct {
	ctx       context.Context
	channelID string
	guildID   string
	user      string // display name
	userID    string
	// via is the front end it came from: entity.CommandViaSlash or
	// entity.CommandViaPrefix.
	via   string
	args  map[string]string
	reply replier
}

// str returns the named option's value, trimmed; "" when it was not given.
func (inv *invocation) str(name string) string { return strings.TrimSpace(inv.args[name]) }

// commands lists every command, in the order Discord shows them.
func commands() []command {
	return []command{
		{Name: "ping", Description: "Check that the bot is listening", PrefixOnly: true, Run: (*Bot).runPing},
		{Name: "image", Description: "Send the default image", Run: (*Bot).runImage},
		{Name: "rng_image", Description: "Send one random image from all albums", Run: (*Bot).runRngImage},
		{Name: "rng_album", Description: "Send 10 random images from a random album", Run: (*Bot).runRngAlbum},
		{
			Name: "album", Description: "Send 10 random images from a named album",
			Options: []commandOption{albumNameOption()},
			Run:     (*Bot).runAlbum,
		},
		{
			Name: "full_album", Description: "Post a whole album into a thread",
			Options: []commandOption{albumNameOption()},
			Run:     (*Bot).runFullAlbum,
		},
		{
			Name: "album_mode", Description: "Set an album's delivery type", Manage: true,
			Options: []commandOption{
				{Name: "mode", Description: "Delivery type", Kind: optString, Required: true, Choices: sendModeChoices},
				albumNameOption(),
			},
			Run: (*Bot).runAlbumMode,
		},
		{Name: "album_stats", Description: "Show the top 10 albums by positive reaction count", Run: (*Bot).runAlbumStats},
		{
			Name: "schedule", Description: "Manage Discord delivery rules", DefaultSub: "list",
			Subcommands: []command{
				{Name: "list", Description: "List delivery rules", Run: (*Bot).runScheduleList},
				{
					Name: "add", Description: "Add a delivery rule", Manage: true,
					Options: []commandOption{
						{Name: "trigger", Description: "What fires the rule", Kind: optString, Required: true, Choices: triggerChoices},
						{Name: "channel", Description: "Target channel", Kind: optChannel, Required: true},
						{Name: "interval", Description: `Scheduled and digest: Go duration or cron, e.g. "6h"`, Kind: optString},
						{Name: "history_size", Description: "Scheduled only: exclude this many recent albums", Kind: optInteger},
						{Name: "name", Description: "Optional label", Kind: optString, Rest: true},
					},
					Run: (*Bot).runScheduleAdd,
				},
				{
					Name: "remove", Description: "Remove a delivery rule", Manage: true,
					Options: []commandOption{{Name: "id", Description: "Rule id (see /schedule list)", Kind: optInteger, Required: true}},
					Run:     (*Bot).runScheduleRemove,
				},
			},
		},
	}
}

func albumNameOption() commandOption {
	return commandOption{Name: "name", Description: "Album name", Kind: optString, Required: true, Rest: true}
}

// sendModeChoices offers every send mode.
func sendModeChoices() [][2]string {
	var out [][2]string
	for _, m := range entity.SendModes() {
		out = append(out, [2]string{string(m.Mode), string(m.Mode)})
	}

	return out
}

// triggerChoices offers every trigger type, naming the channel a forum one
// needs.
func triggerChoices() [][2]string {
	var out [][2]string

	for _, t := range entity.Triggers() {
		label := t.Type
		if t.NeedsForum {
			label += " (forum channel)"
		}

		out = append(out, [2]string{label, t.Type})
	}

	return out
}

// findCommand returns the command called name in list.
func findCommand(list []command, name string) (command, bool) {
	for _, c := range list {
		if c.Name == name {
			return c, true
		}
	}

	return command{}, false
}

func (b *Bot) runPing(inv *invocation) { inv.reply.Text("pong") }

func (b *Bot) runImage(inv *invocation) {
	img, err := b.imagesUC.GetImage(inv.ctx)
	if err != nil {
		b.l.Error(fmt.Errorf("command image: %w", err))
		inv.reply.Text("Failed to get image.")

		return
	}

	b.replyFiles(inv, "", []entity.Image{img})
}

func (b *Bot) runRngImage(inv *invocation) {
	img, err := b.imagesUC.GetRandom(inv.ctx)
	if err != nil {
		b.l.Error(fmt.Errorf("command rng_image: %w", err))
		inv.reply.Text("Failed to get a random image.")

		return
	}

	b.replyFiles(inv, img.AlbumName, []entity.Image{img})
}

func (b *Bot) runRngAlbum(inv *invocation) {
	imgs, err := b.imagesUC.GetRandomAlbumImages(inv.ctx, albumPoolSize)
	if err != nil {
		b.l.Error(fmt.Errorf("command rng_album: %w", err))
		inv.reply.Text("Failed to get random album.")

		return
	}

	b.replyFitted(inv, albumNameFrom(imgs), imgs)
}

func (b *Bot) runAlbum(inv *invocation) {
	name := inv.str("name")

	imgs, err := b.imagesUC.GetAlbumImages(inv.ctx, name, albumPoolSize)
	if err != nil {
		b.l.Error(fmt.Errorf("command album %q: %w", name, err))
		inv.reply.Text(fmt.Sprintf("Album %q not found or empty.", name))

		return
	}

	b.replyFitted(inv, name, imgs)
}

// replyFiles downloads imgs whole and replies with them.
func (b *Bot) replyFiles(inv *invocation, caption string, imgs []entity.Image) {
	files, err := b.downloadPool(inv.ctx, imgs)
	if err != nil {
		b.l.Error(fmt.Errorf("command download: %w", err))
		inv.reply.Text("Failed to download image.")

		return
	}

	inv.reply.Files(caption, files)
}

// replyFitted downloads as many of imgs as fit one message and replies with
// them.
func (b *Bot) replyFitted(inv *invocation, caption string, imgs []entity.Image) {
	files, err := b.downloadAndFit(inv.ctx, inv.channelID, imgs)
	if err != nil {
		b.l.Error(fmt.Errorf("command downloadAndFit %q: %w", caption, err))
		inv.reply.Text("Failed to download images.")

		return
	}

	inv.reply.Files(caption, files)
}

func (b *Bot) runFullAlbum(inv *invocation) {
	name := inv.str("name")

	// Loaded before the thread exists so an empty or missing album reports
	// itself instead of leaving an empty thread behind.
	post, err := b.loadFullAlbum(inv.ctx, name)
	if err != nil {
		inv.reply.Text(capitalize(err.Error()) + ".")
		return
	}

	channelID, messageID, err := inv.reply.Anchor(fmt.Sprintf("Posting full album **%s**…", name))
	if err != nil {
		b.l.Error(fmt.Errorf("command full_album anchor: %w", err))
		return
	}

	threadID, _, err := b.albumThread(channelID, messageID, name)
	if err != nil {
		b.l.Error(fmt.Errorf("command full_album ThreadStart: %w", err))
		inv.reply.Text("Failed to create thread.")

		return
	}

	b.vlog("full_album %q: total=%d images, hasCover=%v", name, post.Total(), post.HasCover)
	sent, remaining := b.sendFullAlbumPage(inv.ctx, threadID, post.Album, post.Cover, post.HasCover, post.Images, 0)
	inv.reply.Text(fullAlbumSummary(name, threadID, sent, remaining))
}

func (b *Bot) runAlbumMode(inv *invocation) {
	name, modeStr := inv.str("name"), inv.str("mode")

	mode, err := entity.ParseAlbumSendMode(modeStr)
	if err != nil {
		inv.reply.Text(fmt.Sprintf("Invalid mode %q. Choose one of %s.", modeStr, choiceValues(sendModeChoices())))
		return
	}

	album, err := b.imagesUC.SetAlbumMode(inv.ctx, name, mode)
	if err != nil {
		b.l.Error(fmt.Errorf("command album_mode %q: %w", name, err))
		inv.reply.Text(fmt.Sprintf("Failed to set mode for album **%s** (not found?).", name))

		return
	}

	inv.reply.Text(fmt.Sprintf("Album **%s** mode set to %s.", album.Name, album.SendMode))
}

// choiceValues lists choices' values for a message, "A, B, or C".
func choiceValues(choices [][2]string) string {
	vals := make([]string, len(choices))
	for i, c := range choices {
		vals[i] = c[1]
	}

	if len(vals) < 2 {
		return strings.Join(vals, "")
	}

	return strings.Join(vals[:len(vals)-1], ", ") + ", or " + vals[len(vals)-1]
}

// albumStatsLimit caps album_stats to the top N albums by positive_rating.
const albumStatsLimit = 10

func (b *Bot) runAlbumStats(inv *invocation) {
	albums, err := b.imagesUC.TopRated(inv.ctx, albumStatsLimit)
	if err != nil {
		b.l.Error(fmt.Errorf("command album_stats: %w", err))
		inv.reply.Text("Failed to load album stats.")

		return
	}

	inv.reply.Embed(albumStatsEmbed(albums))
}

// albumStatsEmbed renders the top-rated albums as a ranked list, one line
// each, e.g. "1. **Vacation** — 42 👍".
func albumStatsEmbed(albums []entity.Album) *discordgo.MessageEmbed {
	desc := "No albums have any reactions yet."
	if len(albums) > 0 {
		var sb strings.Builder
		for idx, a := range albums {
			fmt.Fprintf(&sb, "%d. **%s** — %d 👍\n", idx+1, a.Name, a.PositiveRating)
		}

		desc = sb.String()
	}

	return &discordgo.MessageEmbed{Title: "Top-rated albums", Description: desc, Color: embedColorDefault}
}

func (b *Bot) runScheduleList(inv *invocation) {
	rules, err := b.rulesUC.List(inv.ctx)
	if err != nil {
		b.l.Error(fmt.Errorf("command schedule list: %w", err))
		inv.reply.Text("Failed to load delivery rules.")

		return
	}

	inv.reply.Text(formatRulesList(rules))
}

func (b *Bot) runScheduleAdd(inv *invocation) {
	rule := entity.DeliveryRule{
		GuildID:      inv.guildID,
		Name:         inv.str("name"),
		TriggerType:  inv.str("trigger"),
		ChannelID:    normalizeChannelArg(inv.str("channel")),
		SendInterval: inv.str("interval"),
		Enabled:      true,
	}
	if _, err := fmt.Sscan(inv.str("history_size"), &rule.HistorySize); err != nil {
		rule.HistorySize = 0
	}

	created, err := b.rulesUC.Create(inv.ctx, rule)
	if err != nil {
		inv.reply.Text("Failed to add rule: " + err.Error())
		return
	}

	inv.reply.Text(fmt.Sprintf("Added rule #%d.\n%s", created.ID, formatRuleLine(created)))
}

func (b *Bot) runScheduleRemove(inv *invocation) {
	var id int64
	if _, err := fmt.Sscan(inv.str("id"), &id); err != nil {
		inv.reply.Text("id must be a number (see the schedule list).")
		return
	}

	if err := b.rulesUC.Delete(inv.ctx, id); err != nil {
		b.l.Error(fmt.Errorf("command schedule remove %d: %w", id, err))
		inv.reply.Text("Failed to remove rule.")

		return
	}

	inv.reply.Text(fmt.Sprintf("Removed rule #%d.", id))
}

// formatRulesList renders all delivery rules as a Discord message.
func formatRulesList(rules []entity.DeliveryRule) string {
	if len(rules) == 0 {
		return "No delivery rules configured. Use /schedule add to create one."
	}

	var sb strings.Builder

	sb.WriteString("Delivery rules\n")

	for _, r := range rules {
		sb.WriteString(formatRuleLine(r))
		sb.WriteString("\n")
	}

	return sb.String()
}

// formatRuleLine renders one delivery rule as a single line.
func formatRuleLine(r entity.DeliveryRule) string {
	status := "on"
	if !r.Enabled {
		status = "off"
	}

	label := r.Name
	if label == "" {
		label = "(unnamed)"
	}

	extra := ""
	if spec, ok := entity.LookupTrigger(r.TriggerType); ok && spec.FiresOnSchedule {
		extra = " every " + r.SendInterval
		if spec.UsesHistory {
			extra += fmt.Sprintf(", history %d", r.HistorySize)
		}
	}

	return fmt.Sprintf("• #%d [%s] %s → <#%s>%s (%s)", r.ID, r.TriggerType, label, r.ChannelID, extra, status)
}

// normalizeChannelArg turns a <#id> channel mention into the bare id.
func normalizeChannelArg(v string) string {
	v = strings.TrimSpace(v)
	if strings.HasPrefix(v, "<#") && strings.HasSuffix(v, ">") && len(v) > 3 {
		return strings.TrimSuffix(strings.TrimPrefix(v, "<#"), ">")
	}

	return v
}

// canManage reports whether permission bits allow changing configuration.
func canManage(perms int64) bool {
	return perms&discordgo.PermissionManageChannels != 0 || perms&discordgo.PermissionAdministrator != 0
}
