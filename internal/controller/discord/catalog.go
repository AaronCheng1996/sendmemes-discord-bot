// Album catalogs. A catalog rule keeps one post per album in a forum channel:
// a sync's new album opens one, the album's later files go into it, a renamed
// album renames it, and BackfillCatalog posts every album the forum has no
// post for yet. A post's first message is the album delivered as the rule
// styles it, so the forum's gallery view shows each album's cover.
//
// Every post is opened through ensureCatalogPost, under catalogMu, so a
// backfill and a sync can never open two posts for one album.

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

const (
	// catalogBackfillPause spaces a backfill's posts, so a library of
	// hundreds of albums trickles into the forum instead of hammering it.
	catalogBackfillPause = 2 * time.Second
	// catalogFailureStreak is how many posts in a row may fail before a
	// backfill gives up: by then the cause is the forum or the source, not
	// one album.
	catalogFailureStreak = 3
	// catalogFailuresListed caps the failures a run names.
	catalogFailuresListed = 20
)

var (
	errNotForum           = errors.New("not a forum or media channel")
	errNothingPosted      = errors.New("the album produced nothing to post (see the server logs)")
	errCatalogUnavailable = errors.New("the album catalog is not available")
	errBackfillRunning    = errors.New("a backfill of this catalog is already running")
	errBackfillFruitless  = errors.New("no album could be posted")
	errBotLacksPermission = errors.New("the bot lacks permissions")
)

// forumPost asks for a silent post and carries back why opening one failed.
// See sendContext.Post.
type forumPost struct {
	// Silent posts the first message without notifying anyone.
	Silent bool
	Err    error
}

// catalogPostOptions tunes ensureCatalogPost.
type catalogPostOptions struct {
	// silent opens a post without notifying anyone: what a backfill wants.
	silent bool
	// verify checks that a recorded post still exists before trusting it,
	// and opens a fresh one when it was deleted on Discord.
	verify bool
}

// ensureCatalogPost returns album's post in rule's forum, opening one when the
// forum has none. opened reports whether this call opened it.
func (b *Bot) ensureCatalogPost(
	ctx context.Context,
	rule *entity.DeliveryRule,
	album *entity.Album,
	opts catalogPostOptions,
) (post entity.CatalogPost, opened bool, err error) {
	b.catalogMu.Lock()
	defer b.catalogMu.Unlock()

	post, found, err := b.catalogUC.Post(ctx, rule.ChannelID, album.ID)
	if err != nil {
		return entity.CatalogPost{}, false, fmt.Errorf("look up the post: %w", err)
	}

	if found {
		if !opts.verify || b.catalogPostExists(&post) {
			return post, false, nil
		}

		b.l.Info("catalog: the post for %q in forum %s was deleted, opening a new one", album.Name, rule.ChannelID)

		if err = b.catalogUC.Forget(ctx, post.ChannelID, post.AlbumID); err != nil {
			return entity.CatalogPost{}, false, fmt.Errorf("forget the deleted post: %w", err)
		}
	}

	post, err = b.openCatalogPost(ctx, rule, album, opts.silent)
	if err != nil {
		return entity.CatalogPost{}, false, err
	}

	return post, true, nil
}

// catalogPostExists reports whether post's thread is still on Discord. Only an
// answer of "unknown channel" counts as gone: any other failure keeps the post,
// since opening a second one is the worse mistake.
func (b *Bot) catalogPostExists(post *entity.CatalogPost) bool {
	_, err := b.lookupChannel(post.ThreadID)

	return restErrorCode(err) != discordgo.ErrCodeUnknownChannel
}

// openCatalogPost delivers album into rule's forum, which opens its post, and
// records the post.
func (b *Bot) openCatalogPost(ctx context.Context, rule *entity.DeliveryRule, album *entity.Album, silent bool) (entity.CatalogPost, error) {
	// Checked first: aimed at an ordinary channel, the delivery below would
	// post a plain message there instead of failing.
	if !b.isForum(rule.ChannelID) {
		return entity.CatalogPost{}, fmt.Errorf("channel %s: %w", rule.ChannelID, errNotForum)
	}

	style := entity.MergeMessageStyle(b.appStyle(ctx), rule.Style())
	outcome := &forumPost{Silent: silent}
	sc := sendContext{RuleName: rule.Name, ChannelID: rule.ChannelID, SendMode: rule.SendMode, Post: outcome}

	msg := b.deliverAlbum(ctx, rule.ChannelID, *album, sc, style)
	if msg == nil {
		if outcome.Err != nil {
			return entity.CatalogPost{}, outcome.Err
		}

		return entity.CatalogPost{}, errNothingPosted
	}

	post := entity.CatalogPost{ChannelID: rule.ChannelID, AlbumID: album.ID, ThreadID: msg.ChannelID, RuleID: rule.ID}
	if err := b.catalogUC.Remember(ctx, &post); err != nil {
		return entity.CatalogPost{}, fmt.Errorf("opened post %s but could not record it, so the next pass may open another: %w",
			msg.ChannelID, err)
	}

	b.vlog("catalog: opened post %s for %q in forum %s", post.ThreadID, album.Name, rule.ChannelID)

	return post, nil
}

// catalogTally counts what one pass over a catalog did.
type catalogTally struct {
	opened, updated, failed int
	failures                []string
}

func (t *catalogTally) fail(albumName string, err error) {
	t.failed++
	if len(t.failures) < catalogFailuresListed {
		t.failures = append(t.failures, fmt.Sprintf("%s: %v", albumName, err))
	}
}

func (t *catalogTally) any() bool { return t.opened+t.updated+t.failed > 0 }

// syncCatalogs applies a sync's report to the album catalogs: a new album
// opens its post in every catalog that covers it, new files go into the
// album's post (opening one when the forum has none), and a renamed album
// renames its posts. The first import is left alone, as discovery
// notifications leave it: a backfill posts a fresh library in one go.
func (b *Bot) syncCatalogs(ctx context.Context, report *entity.SyncReport) {
	if b.catalogUC == nil || report.InitialImport {
		return
	}

	for i := range report.Notices {
		if report.Notices[i].EventType == entity.SyncEventAlbumRenamed {
			b.renameCatalogPosts(ctx, &report.Notices[i])
		}
	}

	if len(report.Events) == 0 {
		return
	}

	rules, err := b.rulesUC.ListActiveByTrigger(ctx, entity.TriggerCatalog)
	if err != nil {
		b.l.Error(fmt.Errorf("syncCatalogs ListActiveByTrigger: %w", err))

		return
	}

	for i := range rules {
		b.syncCatalogRule(ctx, &rules[i], report.Events)
	}
}

// syncCatalogRule applies a sync's discovery events to one catalog rule, and
// records a run when it changed anything.
func (b *Bot) syncCatalogRule(ctx context.Context, rule *entity.DeliveryRule, events []entity.SyncEvent) {
	started := time.Now().UTC()

	var tally catalogTally

	for i := range events {
		if rule.AlbumFilter.Matches(events[i].AlbumPath) {
			b.catalogSyncEvent(ctx, rule, &events[i], &tally)
		}
	}

	if tally.any() {
		b.recordCatalogRun(ctx, rule, started, "sync", &tally, "")
	}
}

// catalogSyncEvent applies one discovery event to rule's catalog.
func (b *Bot) catalogSyncEvent(ctx context.Context, rule *entity.DeliveryRule, ev *entity.SyncEvent, tally *catalogTally) {
	album, err := b.imagesUC.GetAlbumByID(ctx, ev.AlbumID)
	if err != nil {
		tally.fail(ev.AlbumName, err)

		return
	}

	addsFiles := ev.EventType == entity.SyncEventFilesAdded

	post, opened, err := b.ensureCatalogPost(ctx, rule, &album, catalogPostOptions{verify: addsFiles})
	if err != nil {
		tally.fail(album.Name, err)

		return
	}

	if opened {
		// A new post shows the album as it is now, its new files included.
		tally.opened++

		return
	}

	if !addsFiles {
		return
	}

	// The new files go into the album's post, worded like a discovery post.
	// The rule's own style is for a post's first message, so the reply
	// takes the app defaults instead.
	reply := *rule
	reply.ChannelID = post.ThreadID
	reply.MessageStyle = entity.MessageStyle{}
	b.postDiscoveredMedia(ctx, reply, *ev)

	tally.updated++
}

// renameCatalogPosts retitles every catalog post of a renamed album, and
// re-tags it, since a rename can move the album under other folders.
func (b *Bot) renameCatalogPosts(ctx context.Context, ev *entity.SyncEvent) {
	posts, err := b.catalogUC.PostsForAlbum(ctx, ev.AlbumID)
	if err != nil {
		b.l.Error(fmt.Errorf("renameCatalogPosts %q: %w", ev.AlbumName, err))

		return
	}

	if len(posts) == 0 {
		return
	}

	album, err := b.imagesUC.GetAlbumByID(ctx, ev.AlbumID)
	if err != nil {
		b.l.Error(fmt.Errorf("renameCatalogPosts GetAlbumByID %d: %w", ev.AlbumID, err))

		return
	}

	for i := range posts {
		b.renameCatalogPost(ctx, &posts[i], &album)
	}
}

// renameCatalogPost retitles and re-tags one post after album.
func (b *Bot) renameCatalogPost(ctx context.Context, post *entity.CatalogPost, album *entity.Album) {
	// An archived post takes no edit unless the edit also unarchives it.
	unarchive := false
	edit := &discordgo.ChannelEdit{Name: forumPostName(album), Archived: &unarchive}

	if forum, ok := b.forumChannel(post.ChannelID); ok {
		if tags, terr := b.postTags(forum, album); terr == nil {
			edit.AppliedTags = &tags
		}
	}

	_, err := b.session.ChannelEditComplex(post.ThreadID, edit)
	if err == nil {
		return
	}

	if restErrorCode(err) != discordgo.ErrCodeUnknownChannel {
		b.l.Error(fmt.Errorf("rename catalog post %s to %q: %w", post.ThreadID, album.Name, err))

		return
	}

	// Deleted on Discord: the next sync or backfill opens a new one.
	if ferr := b.catalogUC.Forget(ctx, post.ChannelID, post.AlbumID); ferr != nil {
		b.l.Error(fmt.Errorf("forget deleted catalog post %s: %w", post.ThreadID, ferr))
	}
}

// BackfillCatalog posts every album in catalog rule ruleID's scope that its
// forum has no post for yet, oldest first and silently. It stops early when
// several posts fail in a row or the server runs out of active threads, and
// reports what it did either way; a second run picks up where it stopped.
func (b *Bot) BackfillCatalog(ctx context.Context, ruleID int64) (entity.CatalogBackfillResult, error) {
	if b.catalogUC == nil {
		return entity.CatalogBackfillResult{}, errCatalogUnavailable
	}

	rule, err := b.rulesUC.Get(ctx, ruleID)
	if err != nil {
		return entity.CatalogBackfillResult{}, err
	}

	if rule.TriggerType != entity.TriggerCatalog {
		return entity.CatalogBackfillResult{}, fmt.Errorf("rule %d is a %s rule: %w", ruleID, rule.TriggerType, entity.ErrNotCatalogRule)
	}

	if !b.claimBackfill(ruleID) {
		return entity.CatalogBackfillResult{}, fmt.Errorf("rule %d: %w", ruleID, errBackfillRunning)
	}
	defer b.releaseBackfill(ruleID)

	res := entity.CatalogBackfillResult{RuleID: rule.ID, ChannelID: rule.ChannelID}
	if ferr := b.checkCatalogForum(rule.ChannelID); ferr != nil {
		return res, ferr
	}

	albums, err := b.catalogUC.Unposted(ctx, rule.ChannelID, rule.AlbumFilter)
	if err != nil {
		return res, err
	}

	res.Pending = len(albums)
	started := time.Now().UTC()

	var tally catalogTally

	res.Stopped = b.backfillAlbums(ctx, &rule, albums, &tally)
	res.Posted, res.Failed, res.Failures = tally.opened, tally.failed, tally.failures

	b.recordCatalogRun(ctx, &rule, started, "backfill", &tally, res.Stopped)

	if res.Posted == 0 && res.Failed > 0 {
		return res, fmt.Errorf("%w; first failure: %s", errBackfillFruitless, res.Failures[0])
	}

	return res, nil
}

// backfillAlbums posts albums one by one and returns why it stopped early,
// empty when it got through them all.
func (b *Bot) backfillAlbums(ctx context.Context, rule *entity.DeliveryRule, albums []entity.Album, tally *catalogTally) string {
	streak := 0

	for i := range albums {
		_, opened, err := b.ensureCatalogPost(ctx, rule, &albums[i], catalogPostOptions{silent: true})

		switch {
		case err != nil:
			tally.fail(albums[i].Name, err)

			if restErrorCode(err) == discordgo.ErrCodeMaximumNumberOfActiveThreadsReached {
				return "the server has reached Discord's limit on active threads; run the backfill again once older posts have archived"
			}
			// A missing tag is this album's problem, not the forum's.
			if !errors.Is(err, errForumNeedsTag) {
				streak++
			}

			if streak >= catalogFailureStreak {
				return fmt.Sprintf("%d posts failed in a row", streak)
			}
		case opened:
			tally.opened++
			streak = 0
		default:
			// A sync posted it while the backfill was running.
			streak = 0
		}

		if i < len(albums)-1 && !b.pause(ctx, catalogBackfillPause) {
			return "the bot is shutting down"
		}
	}

	return ""
}

// checkCatalogForum fails when channelID cannot hold a catalog: it is not a
// forum or media channel, or the bot may not open posts with files in it.
func (b *Bot) checkCatalogForum(channelID string) error {
	ch, err := b.lookupChannel(channelID)
	if err != nil {
		return fmt.Errorf("cannot read channel %s: %w", channelID, err)
	}

	if !isForumType(ch.Type) {
		return fmt.Errorf("channel %s (#%s): %w", channelID, ch.Name, errNotForum)
	}

	perms, err := b.botChannelPermissions(channelID)
	if err != nil || perms&discordgo.PermissionAdministrator != 0 {
		// Without a cache to compute from, Discord's own answer to the first
		// post is the check.
		return nil //nolint:nilerr // an unknown permission set is not a failure
	}

	required := []struct {
		bit  int64
		name string
	}{
		{discordgo.PermissionViewChannel, "View Channel"},
		{discordgo.PermissionSendMessages, "Send Messages"},
		{discordgo.PermissionAttachFiles, "Attach Files"},
	}

	var missing []string

	for _, p := range required {
		if perms&p.bit == 0 {
			missing = append(missing, p.name)
		}
	}

	if len(missing) > 0 {
		return fmt.Errorf("%w in #%s: %s", errBotLacksPermission, ch.Name, strings.Join(missing, ", "))
	}

	if perms&discordgo.PermissionSendMessagesInThreads == 0 {
		b.l.Warn("catalog #%s: the bot lacks Send Messages in Threads, so new files cannot be added to existing posts", ch.Name)
	}

	return nil
}

// claimBackfill marks ruleID's backfill as running, reporting false when one
// already is.
func (b *Bot) claimBackfill(ruleID int64) bool {
	b.backfillMu.Lock()
	defer b.backfillMu.Unlock()

	if b.backfills[ruleID] {
		return false
	}

	b.backfills[ruleID] = true

	return true
}

func (b *Bot) releaseBackfill(ruleID int64) {
	b.backfillMu.Lock()
	defer b.backfillMu.Unlock()

	delete(b.backfills, ruleID)
}

// pause waits d, reporting false when ctx ends or the bot stops first.
func (b *Bot) pause(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()

	select {
	case <-t.C:
		return true
	case <-ctx.Done():
		return false
	case <-b.stopCh:
		return false
	}
}

// catalogTaskName labels a catalog rule's runs in the System log. Backfills
// and syncs share it, so a later success clears an earlier failure's alert.
func catalogTaskName(rule *entity.DeliveryRule) string {
	if rule.Name != "" {
		return rule.Name
	}

	return fmt.Sprintf("catalog rule #%d", rule.ID)
}

// recordCatalogRun writes one row to the run log for a pass over rule's
// catalog. Any failed post fails the run, which raises an alert.
func (b *Bot) recordCatalogRun(ctx context.Context, rule *entity.DeliveryRule, started time.Time, trigger string, tally *catalogTally, stopped string) {
	status := entity.TaskRunSucceeded
	if tally.failed > 0 || stopped != "" {
		status = entity.TaskRunFailed
	}

	summary := fmt.Sprintf("%s: %d post(s) opened, %d updated, %d failed", capitalize(trigger), tally.opened, tally.updated, tally.failed)
	if stopped != "" {
		summary += "; stopped: " + stopped
	}

	b.recordRun(ctx, &entity.TaskRun{
		Source:    entity.TaskRunSourceCatalog,
		Task:      catalogTaskName(rule),
		Status:    status,
		StartedAt: started,
		Summary:   summary,
		Detail: map[string]any{
			"trigger":    trigger,
			"rule_id":    rule.ID,
			"channel_id": rule.ChannelID,
			"opened":     tally.opened,
			"updated":    tally.updated,
			"failed":     tally.failed,
			"failures":   tally.failures,
			"stopped":    stopped,
		},
		Error: strings.Join(tally.failures, "\n"),
	})
}
