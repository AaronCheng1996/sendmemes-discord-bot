// The bot's side of usecase.AdminRuntime: the dashboard's manual triggers
// (send now, album and rule previews, sync now) and the connection status.
// The catalog backfill lives with the rest of the catalog, in catalog.go.

package discord

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
)

// TriggerScheduleNow sends a random album immediately to channelID.
func (b *Bot) TriggerScheduleNow(ctx context.Context, channelID string, historySize int) (entity.ManualScheduleTriggerResult, error) {
	ch := strings.TrimSpace(channelID)
	if ch == "" {
		return entity.ManualScheduleTriggerResult{}, fmt.Errorf("send channel is not configured")
	}
	// Manual triggers are not tied to a rule, so reuse whichever scheduled rule
	// targets this channel — for its styling and, just as importantly, for the
	// album scope, so "send now" cannot reach albums the rule itself excludes.
	style, rule := b.baseStyleForChannel(ctx, ch)

	return b.doScheduledSend(sendContext{RuleName: rule.Name, ChannelID: ch, SendMode: rule.SendMode}, historySize, &style, rule.AlbumFilter, rule.Selection)
}

// SendAlbumTest posts a one-off preview of albumID to channelID.
// It does not call MarkAlbumSent and does not affect anti-repeat scheduling.
func (b *Bot) SendAlbumTest(ctx context.Context, channelID string, albumID int) (entity.ManualScheduleTriggerResult, error) {
	ch := strings.TrimSpace(channelID)
	if ch == "" {
		return entity.ManualScheduleTriggerResult{}, fmt.Errorf("send channel is not configured")
	}
	album, err := b.imagesUC.GetAlbumByID(ctx, albumID)
	if err != nil {
		return entity.ManualScheduleTriggerResult{}, err
	}
	// The album is named explicitly here, so the rule's album scope does not
	// apply — a test send is allowed to preview anything.
	style, rule := b.baseStyleForChannel(ctx, ch)

	msg := b.deliverAlbum(ctx, ch, album, sendContext{Test: true, RuleName: rule.Name, ChannelID: ch}, style)
	if msg == nil {
		return entity.ManualScheduleTriggerResult{}, fmt.Errorf("failed to send test preview (see server logs)")
	}
	return entity.ManualScheduleTriggerResult{
		Triggered: true,
		AlbumID:   album.ID,
		AlbumName: album.Name,
		ChannelID: ch,
		MessageID: msg.ID,
	}, nil
}

// SendRuleTest posts a preview of one album styled exactly as ruleID would
// style it, so the Schedule page can show what a rule actually produces —
// including event rules, which otherwise only fire from a sync. For a digest
// rule it posts the digest of the period so far instead.
func (b *Bot) SendRuleTest(ctx context.Context, ruleID int64, albumID int) (entity.ManualScheduleTriggerResult, error) {
	rule, err := b.rulesUC.Get(ctx, ruleID)
	if err != nil {
		return entity.ManualScheduleTriggerResult{}, err
	}
	ch := strings.TrimSpace(rule.ChannelID)
	if ch == "" {
		return entity.ManualScheduleTriggerResult{}, fmt.Errorf("rule %d has no channel", ruleID)
	}

	// A digest posts no album: its preview is the recap of the period so far.
	if rule.TriggerType == entity.TriggerDigest {
		msg, _, derr := b.sendDigest(ctx, &rule, time.Now(), true)
		if derr != nil {
			return entity.ManualScheduleTriggerResult{}, derr
		}

		return entity.ManualScheduleTriggerResult{Triggered: true, ChannelID: ch, MessageID: msg.ID}, nil
	}

	album, err := b.pickTestAlbum(ctx, albumID, &rule)
	if err != nil {
		return entity.ManualScheduleTriggerResult{}, err
	}

	style := entity.MergeMessageStyle(b.appStyle(ctx), rule.Style())
	sc := sendContext{Test: true, RuleName: rule.Name, ChannelID: ch, SendMode: rule.SendMode}

	msg := b.deliverAlbum(ctx, ch, album, sc, style)
	if msg == nil {
		return entity.ManualScheduleTriggerResult{}, fmt.Errorf("failed to send rule preview (see server logs)")
	}
	return entity.ManualScheduleTriggerResult{
		Triggered: true,
		AlbumID:   album.ID,
		AlbumName: album.Name,
		ChannelID: ch,
		MessageID: msg.ID,
	}, nil
}

// pickTestAlbum resolves the album a rule preview should use: the requested one
// when given, otherwise a random album drawn exactly as a real send would draw
// it — anti-repeat aware, inside the rule's own album scope and weighted by its
// selection, so the preview shows what the rule will actually post.
func (b *Bot) pickTestAlbum(ctx context.Context, albumID int, rule *entity.DeliveryRule) (entity.Album, error) {
	if albumID > 0 {
		return b.imagesUC.GetAlbumByID(ctx, albumID)
	}

	return b.imagesUC.GetScheduledAlbum(ctx, rule.HistorySize, rule.AlbumFilter, rule.Selection, rule.SendMode)
}

// TriggerSyncNow runs a media sync immediately and posts notifications.
func (b *Bot) TriggerSyncNow(ctx context.Context) (entity.SyncReport, error) {
	started := time.Now().UTC()
	report, err := b.syncUC.SyncImages(ctx)
	// Recorded here as well as in doSync, so a manual sync is as visible in the
	// System log as a scheduled one — the "trigger" field is what tells them apart.
	b.recordSyncRun(ctx, "manual", started, &report, err)
	if err != nil {
		return entity.SyncReport{}, err
	}
	b.notifySyncEvents(ctx, report)
	b.syncCatalogs(ctx, &report)
	return report, nil
}

// GetDiscordStatus returns current session online status and username.
func (b *Bot) GetDiscordStatus(_ context.Context) (connected bool, user string) {
	if b.session == nil || b.session.State == nil || b.session.State.User == nil {
		return false, ""
	}
	return b.session.DataReady, b.session.State.User.Username
}
