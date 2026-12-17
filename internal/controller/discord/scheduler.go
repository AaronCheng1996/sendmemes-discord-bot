package discord

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/AaronCheng1996/sendmemes-discord-bot/config"
	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
	"github.com/AaronCheng1996/sendmemes-discord-bot/pkg/schedulespec"
)

// scheduleReconcileInterval is how often the manager reloads scheduled rules
// from the DB so UI/slash changes take effect without a restart.
const scheduleReconcileInterval = 30 * time.Second

// ---------------------------------------------------------------------------
// pCloud sync scheduler
// ---------------------------------------------------------------------------

func (b *Bot) runSyncScheduler() {
	if !syncSourceConfigured(b.cfg) {
		b.l.Info("pCloud sync disabled (no credentials configured)")
		return
	}
	b.doSync()
	for {
		intervalStr, err := b.appSettingsUC.GetSyncInterval(context.Background())
		if err != nil {
			b.l.Error(fmt.Errorf("runSyncScheduler GetSyncInterval: %w", err))
			intervalStr = b.cfg.PCloud.SyncInterval
		}
		// The interval is re-read every round so runtime edits from the
		// Connection page take effect on the next tick. It may be a Go
		// duration or a cron expression.
		wait := b.nextSyncWait(intervalStr)
		timer := time.NewTimer(wait)
		select {
		case <-timer.C:
			b.doSync()
		case <-b.stopCh:
			timer.Stop()
			return
		}
	}
}

// syncSourceConfigured reports whether the media source has what it needs to
// sync on a schedule. Only pCloud needs credentials. A local directory needs
// none, so MEDIA_SOURCE=local must not be held to the pCloud check, which
// predates it and used to disable the scheduled sync for every local setup.
// The source names are matched the way buildMediaSource matches them.
func syncSourceConfigured(cfg *config.Config) bool {
	switch strings.ToLower(strings.TrimSpace(cfg.Media.Source)) {
	case "", entity.MediaSourcePCloud:
		return cfg.PCloud.AccessToken != "" || cfg.PCloud.Username != ""
	case entity.MediaSourceLocal:
		return true
	default:
		return false
	}
}

// nextSyncWait resolves how long to wait before the next sync from intervalStr,
// falling back to the env default and finally to one hour when parsing fails.
func (b *Bot) nextSyncWait(intervalStr string) time.Duration {
	spec, err := schedulespec.Parse(intervalStr)
	if err != nil {
		b.l.Error(fmt.Errorf("runSyncScheduler: invalid sync interval %q, using env default: %w", intervalStr, err))
		spec, err = schedulespec.Parse(b.cfg.PCloud.SyncInterval)
		if err != nil {
			return time.Hour
		}
	}
	next := spec.Next(time.Now())
	if next.IsZero() {
		return time.Hour
	}
	if wait := time.Until(next); wait > 0 {
		return wait
	}
	return time.Hour
}

func (b *Bot) doSync() {
	ctx := context.Background()
	b.l.Info("pCloud sync started")
	started := time.Now().UTC()
	report, err := b.syncUC.SyncImages(ctx)
	b.recordSyncRun(ctx, "scheduled", started, &report, err)
	if err != nil {
		b.l.Error(fmt.Errorf("doSync: %w", err))
		return
	}
	b.l.Info("pCloud sync completed")
	if report.EmptyScan {
		b.l.Warn("sync found no media at all — skipped the missing-album pass (check the source configuration and credentials)")
	}
	if len(report.MissingAlbums) > 0 {
		b.l.Info("sync flagged %d album(s) as missing (hidden from the dashboard and excluded from scheduled sends until their folder returns): %s",
			len(report.MissingAlbums), strings.Join(report.MissingAlbums, ", "))
	}
	if len(report.Notices) > 0 {
		b.vlog("sync recorded %d activity-log notice(s) (removals/renames); not delivered to Discord", len(report.Notices))
	}
	b.notifySyncEvents(ctx, report)
	b.syncCatalogs(ctx, &report)
}

// recordSyncRun writes one row to the durable run log describing a sync,
// whichever way it was started. The counts it keeps are the ones nobody can
// reconstruct from the albums table afterwards: what this particular run found,
// retired and renamed. It also raises or resolves the empty-scan alert (see
// alertSyncScan), since that is decided by the same report.
func (b *Bot) recordSyncRun(ctx context.Context, trigger string, started time.Time, report *entity.SyncReport, runErr error) {
	newImages, newVideos := 0, 0
	for i := range report.Events {
		newImages += report.Events[i].NewImages
		newVideos += report.Events[i].NewVideos
	}
	removedImages, removedVideos := 0, 0
	for i := range report.Notices {
		removedImages += report.Notices[i].RemovedImages
		removedVideos += report.Notices[i].RemovedVideos
	}

	detail := map[string]any{
		"trigger":        trigger,
		"albums_changed": len(report.Events),
		"new_images":     newImages,
		"new_videos":     newVideos,
		"removed_images": removedImages,
		"removed_videos": removedVideos,
		"missing_albums": report.MissingAlbums,
		"notices":        len(report.Notices),
		"empty_scan":     report.EmptyScan,
		"initial_import": report.InitialImport,
	}

	status := entity.TaskRunSucceeded
	summary := fmt.Sprintf("%d album(s) changed, +%d image(s) +%d video(s), -%d image(s) -%d video(s)",
		len(report.Events), newImages, newVideos, removedImages, removedVideos)
	switch {
	case runErr != nil:
		status = entity.TaskRunFailed
		summary = "Sync failed"
	case report.EmptyScan:
		// Not an error — the source answered — but the run did nothing and the
		// missing pass was skipped, which is worth spotting in the log.
		summary = "Source returned no media at all; missing-album pass skipped"
	}

	b.alertSyncScan(report, runErr)

	b.recordRun(ctx, &entity.TaskRun{
		Source:    entity.TaskRunSourceSync,
		Task:      trigger,
		Status:    status,
		StartedAt: started,
		Summary:   summary,
		Detail:    detail,
		Error:     errText(runErr),
	})
}

// ---------------------------------------------------------------------------
// Scheduled-send manager (one goroutine per enabled scheduled rule)
// ---------------------------------------------------------------------------

// scheduledHandle tracks a running scheduled-rule goroutine and the rule
// signature it was started with, so the manager can detect changes.
type scheduledHandle struct {
	cancel context.CancelFunc
	sig    string
}

// scheduledRuleSig decides whether a running rule goroutine still matches its
// database row. It hashes updated_at rather than the individual fields: the
// goroutine captures the whole rule by value, so ANY edit — interval, channel,
// styling, album filter — has to restart it. Listing fields here is how editing
// a rule's styling used to silently do nothing until the next restart.
func scheduledRuleSig(r entity.DeliveryRule) string {
	return fmt.Sprintf("%d|%s", r.ID, r.UpdatedAt.UTC().Format(time.RFC3339Nano))
}

// runScheduleManager periodically reconciles the set of running scheduled-rule
// goroutines with the enabled rules that fire on a schedule ('scheduled' and
// 'digest') in the database.
func (b *Bot) runScheduleManager() {
	running := make(map[int64]scheduledHandle)
	stopAll := func() {
		for _, h := range running {
			h.cancel()
		}
	}
	defer stopAll()

	b.reconcileScheduledRules(running)

	ticker := time.NewTicker(scheduleReconcileInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			b.reconcileScheduledRules(running)
		case <-b.stopCh:
			return
		}
	}
}

func (b *Bot) reconcileScheduledRules(running map[int64]scheduledHandle) {
	var rules []entity.DeliveryRule

	for _, trigger := range []string{entity.TriggerScheduled, entity.TriggerDigest} {
		active, err := b.rulesUC.ListActiveByTrigger(context.Background(), trigger)
		if err != nil {
			// Reconciling with half the rules would stop the other half, so a
			// failed read leaves everything running as it was.
			b.l.Error(fmt.Errorf("reconcileScheduledRules %s: %w", trigger, err))

			return
		}

		rules = append(rules, active...)
	}

	seen := make(map[int64]struct{}, len(rules))
	for _, rule := range rules {
		seen[rule.ID] = struct{}{}
		sig := scheduledRuleSig(rule)
		if h, ok := running[rule.ID]; ok {
			if h.sig == sig {
				continue // unchanged
			}
			h.cancel() // the rule was edited — restart
		}
		ctx, cancel := context.WithCancel(context.Background())
		running[rule.ID] = scheduledHandle{cancel: cancel, sig: sig}
		go b.runScheduledRule(ctx, rule)

		b.vlog("schedule manager: started %s rule %d (interval=%s channel=%s albums=%s)",
			rule.TriggerType, rule.ID, rule.SendInterval, rule.ChannelID, rule.AlbumFilter.Describe())
	}

	for id, h := range running {
		if _, ok := seen[id]; !ok {
			h.cancel()
			delete(running, id)
			b.vlog("schedule manager: stopped rule %d (removed or disabled)", id)
		}
	}
}

// runScheduledRule fires one rule on its schedule (a Go duration or a cron
// expression) until its context or the bot's stop channel is canceled. A
// scheduled rule posts an album on each tick, a digest rule its recap.
func (b *Bot) runScheduledRule(ctx context.Context, rule entity.DeliveryRule) {
	spec, err := schedulespec.Parse(rule.SendInterval)
	if err != nil {
		b.l.Info("schedule rule %d disabled (invalid interval %q): %v", rule.ID, rule.SendInterval, err)
		return
	}
	for {
		next := spec.Next(time.Now())
		if next.IsZero() {
			b.l.Info("schedule rule %d disabled (interval %q never fires)", rule.ID, rule.SendInterval)
			return
		}
		timer := time.NewTimer(time.Until(next))
		select {
		case <-timer.C:
			b.fireScheduledRule(&rule, next)
		case <-ctx.Done():
			timer.Stop()
			return
		case <-b.stopCh:
			timer.Stop()
			return
		}
	}
}

// fireScheduledRule runs one tick of rule. firedAt is the tick it was due at,
// which a digest needs to know which period it covers.
func (b *Bot) fireScheduledRule(rule *entity.DeliveryRule, firedAt time.Time) {
	if rule.TriggerType == entity.TriggerDigest {
		b.doDigestSend(rule, firedAt)

		return
	}

	style := entity.MergeMessageStyle(b.appStyle(context.Background()), rule.Style())
	// doScheduledSend logs and records its own failure; a timer has nobody
	// else to hand it to.
	if _, err := b.doScheduledSend(
		sendContext{RuleName: rule.Name, RuleID: rule.ID, ChannelID: rule.ChannelID, SendMode: rule.SendMode},
		rule.HistorySize, &style, rule.AlbumFilter, rule.Selection); err != nil {
		b.vlog("schedule rule %d: send failed: %v", rule.ID, err)
	}
}

// doScheduledSend runs one scheduled push and records it in the durable log, so
// "how did the 2pm send go" is one row on the System log page rather than a
// scroll through the process output.
func (b *Bot) doScheduledSend(sc sendContext, historySize int, style *entity.MessageStyle, filter entity.AlbumPathFilter, selection entity.AlbumSelection) (entity.ManualScheduleTriggerResult, error) {
	ctx := context.Background()
	started := time.Now().UTC()

	if selection == "" {
		// A manual trigger on a channel no scheduled rule owns has no
		// selection of its own; the draw treats that as uniform, and so does
		// the log.
		selection = entity.SelectionUniform
	}

	result, detail, err := b.scheduledSend(ctx, sc, historySize, style, filter, selection)
	detail["history_size"] = historySize
	detail["album_scope"] = filter.Describe()
	detail["selection"] = string(selection)
	detail["channel_id"] = sc.ChannelID
	if sc.RuleID != 0 {
		// Ties the run to its rule even after a rename, and marks it as one
		// the rule's timer fired (see sendContext.RuleID).
		detail["rule_id"] = sc.RuleID
	}

	task := sc.RuleName
	if task == "" {
		// A manual trigger belongs to no rule; name it by where it landed.
		task = "channel " + sc.ChannelID
	}

	status, summary := entity.TaskRunSucceeded, fmt.Sprintf("Posted %q to %s", result.AlbumName, sc.ChannelID)
	switch {
	case err != nil:
		status = entity.TaskRunFailed
		summary = "Scheduled send failed"
		if result.AlbumName != "" {
			summary = fmt.Sprintf("Scheduled send of %q failed", result.AlbumName)
		}
	case !result.Triggered:
		// The album was picked but nothing reached Discord — an empty album, or
		// every attachment over budget. No error came back, so without this the
		// run would read as a success that posted nothing.
		status = entity.TaskRunFailed
		summary = fmt.Sprintf("Selected %q but nothing was delivered", result.AlbumName)
	}

	b.recordRun(ctx, &entity.TaskRun{
		Source:    entity.TaskRunSourceScheduledSend,
		Task:      task,
		Status:    status,
		StartedAt: started,
		Summary:   summary,
		Detail:    detail,
		Error:     errText(err),
	})

	return result, err
}

// scheduledSend is doScheduledSend's actual work, returning the detail payload
// its run row carries alongside the result.
func (b *Bot) scheduledSend(ctx context.Context, sc sendContext, historySize int, style *entity.MessageStyle, filter entity.AlbumPathFilter, selection entity.AlbumSelection) (entity.ManualScheduleTriggerResult, map[string]any, error) {
	detail := map[string]any{}
	channelID := sc.ChannelID

	b.vlog("scheduled send: selecting album (history=%d albums=%s selection=%s)", historySize, filter.Describe(), selection)

	album, err := b.imagesUC.GetScheduledAlbum(ctx, historySize, filter, selection, sc.SendMode)
	if err != nil {
		b.l.Error(fmt.Errorf("doScheduledSend GetScheduledAlbum: %w", err))
		return entity.ManualScheduleTriggerResult{}, detail, err
	}

	mode := effectiveSendMode(album.SendMode, sc)
	detail["album_id"] = album.ID
	detail["album_name"] = album.Name
	detail["send_mode"] = string(mode)

	if sc.SendMode != "" {
		// The run log should say the rule chose the format, or a Single post
		// from an album set to Order reads as a bug.
		detail["send_mode_from"] = "rule"
	}

	b.vlog("scheduled send: album=%q id=%d mode=%s sending to channel %s", album.Name, album.ID, mode, channelID)
	msg := b.deliverAlbum(ctx, channelID, album, sc, *style)
	result := entity.ManualScheduleTriggerResult{
		Triggered: msg != nil,
		AlbumID:   album.ID,
		AlbumName: album.Name,
		ChannelID: channelID,
	}
	if msg != nil {
		b.trackScheduledMsg(msg.ID, album.ID)
		b.vlog("scheduled send: completed album=%q messageID=%s", album.Name, msg.ID)
		result.MessageID = msg.ID
		detail["message_id"] = msg.ID
	}
	// Mark sent regardless of delivery outcome so a broken album is not re-picked
	// on every tick.
	if err := b.imagesUC.MarkAlbumSent(ctx, album.ID); err != nil {
		b.l.Error(fmt.Errorf("doScheduledSend MarkAlbumSent: %w", err))
		return result, detail, err
	}

	return result, detail, nil
}
