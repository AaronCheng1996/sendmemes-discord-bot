package discord

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
	"github.com/bwmarrin/discordgo"
)

// Alert colors: red for a failure, green for a recovery, blue for a test.
const (
	embedColorAlertFailure   = 0xe74c3c
	embedColorAlertRecovered = 0x2ecc71
	embedColorAlertTest      = 0x3498db
)

// maxAlertErrorLen keeps an alert's error excerpt readable; the full text is
// in the task run and the logs.
const maxAlertErrorLen = 1500

// emptyScanTask is the alert task for a sync that found no media at all.
const emptyScanTask = "empty scan"

var errNoDiscordSession = errors.New("the Discord session is not open")

// PostAlert implements usecase.AlertPoster: it posts one alert as an embed.
func (b *Bot) PostAlert(ctx context.Context, channelID string, a *entity.Alert) error {
	if b.session == nil {
		return errNoDiscordSession
	}

	_, err := b.session.ChannelMessageSendComplex(channelID,
		&discordgo.MessageSend{Embeds: []*discordgo.MessageEmbed{alertEmbed(a, time.Local)}},
		discordgo.WithContext(ctx))
	if err != nil {
		return fmt.Errorf("PostAlert: %w", err)
	}

	return nil
}

// alertEmbed renders an alert. Dates are shown in loc.
func alertEmbed(a *entity.Alert, loc *time.Location) *discordgo.MessageEmbed {
	what := a.Source
	if a.Task != "" {
		what += " · " + a.Task
	}

	embed := &discordgo.MessageEmbed{Timestamp: a.At.Format(time.RFC3339)}

	switch a.Kind {
	case entity.AlertRecovered:
		embed.Title = clampRunes("✅ Recovered: "+what, maxEmbedTitle)
		embed.Color = embedColorAlertRecovered
		embed.Description = fmt.Sprintf("Working again after %s since %s.",
			countPhrase(a.Failures, "failure"), a.Since.In(loc).Format("01/02 15:04"))
	case entity.AlertTest:
		embed.Title = "🔔 Test alert"
		embed.Color = embedColorAlertTest
		embed.Description = "Alerts from this bot will be posted in this channel."
	default:
		embed.Title = clampRunes("⚠️ Failed: "+what, maxEmbedTitle)
		embed.Color = embedColorAlertFailure
		embed.Description = failureDescription(a)
		embed.Footer = &discordgo.MessageEmbedFooter{Text: failureFooter(a)}
	}

	return embed
}

func failureDescription(a *entity.Alert) string {
	desc := a.Summary
	if desc == "" {
		desc = "No summary was reported."
	}

	if a.Error != "" {
		// A fence inside the error would end the code block early.
		excerpt := strings.ReplaceAll(clampRunes(a.Error, maxAlertErrorLen), "```", "'''")
		desc += "\n```\n" + excerpt + "\n```"
	}

	return clampRunes(desc, maxEmbedDesc)
}

func failureFooter(a *entity.Alert) string {
	var parts []string
	if a.RunID > 0 {
		parts = append(parts, fmt.Sprintf("Run #%d", a.RunID))
	}

	if a.Suppressed > 0 {
		parts = append(parts, fmt.Sprintf("failed %s more since the last alert", countPhrase(a.Suppressed, "time")))
	}

	if a.Throttle > 0 {
		parts = append(parts, fmt.Sprintf("repeats muted for %s; a recovery notice follows when it works again",
			shortDuration(a.Throttle)))
	}

	return strings.Join(parts, " · ")
}

// shortDuration drops the zero tail of a duration: "6h", "1h30m", "45m".
func shortDuration(d time.Duration) string {
	s := d.String()
	if strings.HasSuffix(s, "m0s") {
		s = strings.TrimSuffix(s, "0s")
	}

	if strings.HasSuffix(s, "h0m") {
		s = strings.TrimSuffix(s, "0m")
	}

	return s
}

// alertSyncScan raises an alert for a sync that found no media at all and
// resolves it once one finds some. Such a run succeeds as far as the run log
// is concerned, so the failed-run alert never sees it.
func (b *Bot) alertSyncScan(report *entity.SyncReport, runErr error) {
	if b.alertsUC == nil || runErr != nil {
		return
	}

	if report.EmptyScan {
		b.alertsUC.Raise(&entity.Alert{
			Source: entity.TaskRunSourceSync,
			Task:   emptyScanTask,
			Summary: "The media source returned no media at all, so the missing-album pass was skipped. " +
				"That usually means broken credentials or a wrong root folder, not an emptied library.",
		})

		return
	}

	b.alertsUC.Resolve(entity.TaskRunSourceSync, emptyScanTask)
}
