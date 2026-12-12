// The per-message upload budget: how many bytes one Discord message may
// carry in a given channel. sendWithBackoff (send.go) is what copes when
// the budget still turns out to be too high.

package discord

import (
	"github.com/bwmarrin/discordgo"
)

const (
	// uploadOverheadBytes is held back from Discord's advertised attachment
	// limit. That limit applies to the whole multipart request rather than the
	// file bytes alone, and a message rejected for being slightly over loses
	// every attachment in it, not just the one that pushed it over.
	uploadOverheadBytes = 512 * 1024

	// minUploadBudget keeps a misconfigured DISCORD_UPLOAD_LIMIT_MB from
	// producing a budget nothing can fit in.
	minUploadBudget = 1024 * 1024
)

// boostTierUploadLimits is the attachment limit a server's boost level grants
// everyone posting in it. Levels below 2 grant nothing beyond the poster's own
// account limit, so they are absent here.
var boostTierUploadLimits = map[discordgo.PremiumTier]int{
	discordgo.PremiumTier2: 50 * 1024 * 1024,
	discordgo.PremiumTier3: 100 * 1024 * 1024,
}

// uploadLimit is the byte budget for one message posted to channelID.
//
// Guessing high is the expensive mistake here: Discord rejects an over-budget
// request outright with 40005, so the whole batch is lost rather than trimmed,
// which looks exactly like the images never existing. The configured floor is
// therefore treated as authoritative unless the channel's guild is known to
// grant more.
func (b *Bot) uploadLimit(channelID string) int {
	limit := b.cfg.Discord.UploadLimitMB * 1024 * 1024
	if boost, ok := b.guildBoostLimit(channelID); ok && boost > limit {
		limit = boost
	}
	if budget := limit - uploadOverheadBytes; budget >= minUploadBudget {
		return budget
	}
	return minUploadBudget
}

// guildBoostLimit resolves channelID's guild boost allowance from the gateway
// state cache (populated by IntentsGuilds). Not found -- a DM, or a thread the
// cache has not seen -- leaves the configured floor standing, which is the safe
// direction to be wrong in.
func (b *Bot) guildBoostLimit(channelID string) (int, bool) {
	if b.session == nil || b.session.State == nil {
		return 0, false
	}
	ch, err := b.session.State.Channel(channelID)
	if err != nil || ch.GuildID == "" {
		return 0, false
	}
	guild, err := b.session.State.Guild(ch.GuildID)
	if err != nil {
		return 0, false
	}
	limit, ok := boostTierUploadLimits[guild.PremiumTier]
	return limit, ok
}
