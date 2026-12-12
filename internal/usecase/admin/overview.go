package admin

import (
	"context"
	"sort"
	"time"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/repo"
	"github.com/AaronCheng1996/sendmemes-discord-bot/pkg/schedulespec"
)

const (
	// overviewUpcomingCap caps the fire times the today timeline lists, so a
	// rule firing every minute cannot flood it; the rest are only counted.
	overviewUpcomingCap = 48
	// overviewPastCap caps the sends that already ran today it lists, the
	// newest kept, for the same reason.
	overviewPastCap = 48
	// maxCountedFires bounds how many of one rule's fires today are counted.
	// A schedule firing every second reaches it; nothing sensible does.
	maxCountedFires = 24 * 60 * 60
	// overviewRunScan is how many of one send source's recent runs the
	// overview reads: today's for the timeline, and each rule's latest to
	// place a duration schedule's next tick.
	overviewRunScan = 200
	// overviewRunWindow is how far back those runs are read. A duration
	// schedule's last tick may well fall before midnight.
	overviewRunWindow = 24 * time.Hour
	// overviewLikelyAlbums is how many albums "likely next" names.
	overviewLikelyAlbums = 3
	// overviewFailureLimit is how many failed runs the overview lists, out
	// of those in overviewFailureWindow; overviewRecentFailures is the
	// shorter window it also counts.
	overviewFailureLimit   = 5
	overviewFailureWindow  = 7 * 24 * time.Hour
	overviewRecentFailures = 24 * time.Hour
	// overviewDays is the length of the activity series.
	overviewDays = 7
	// overviewRecentEvents is how many sync events the overview lists.
	overviewRecentEvents = 5
	// detailRuleID is the run-detail key a timer-fired send records its rule
	// under. Runs from before it existed are matched by name instead.
	detailRuleID = "rule_id"
)

// calendarDay is one day in a zone, as the half-open span [start, end).
type calendarDay struct {
	start, end time.Time
}

// dayOf returns the calendar day t falls on in loc.
func dayOf(t time.Time, loc *time.Location) calendarDay {
	l := t.In(loc)

	return calendarDay{
		start: time.Date(l.Year(), l.Month(), l.Day(), 0, 0, 0, 0, loc),
		end:   time.Date(l.Year(), l.Month(), l.Day()+1, 0, 0, 0, 0, loc),
	}
}

// GetOverview builds the dashboard's landing page: today's sends in tz (what
// ran, what failed, what is still due before midnight), the albums the next
// scheduled send most likely picks, the recent failures, health, the library
// and a week of activity. tz is resolved as GetStats resolves it.
func (uc *UseCase) GetOverview(ctx context.Context, tz string) (entity.Overview, error) {
	loc, err := statsLocation(tz)
	if err != nil {
		return entity.Overview{}, err
	}

	now := time.Now()
	day := dayOf(now, loc)
	out := entity.Overview{GeneratedAt: now.UTC(), TZ: loc.String()}

	fills := []func() error{
		func() error { return uc.fillToday(ctx, &out, now, day) },
		func() error { return uc.fillFailures(ctx, &out, now) },
		func() error { return uc.fillHealth(ctx, &out) },
		func() error { return uc.fillActivity(ctx, &out, day) },
	}

	for _, fill := range fills {
		if ferr := fill(); ferr != nil {
			return entity.Overview{}, ferr
		}
	}

	return out, nil
}

// fillToday builds the today timeline and the "likely next" albums.
func (uc *UseCase) fillToday(ctx context.Context, out *entity.Overview, now time.Time, day calendarDay) error {
	rules, err := uc.rules.List(ctx)
	if err != nil {
		return err
	}

	in := timelineInput{rules: rules, now: now, day: day, started: uc.started}

	for _, source := range []string{entity.TaskRunSourceScheduledSend, entity.TaskRunSourceDigest} {
		runs, today, lerr := uc.recentSendRuns(ctx, source, now, day.start)
		if lerr != nil {
			return lerr
		}

		in.runs = append(in.runs, runs...)
		in.ranToday += today
	}

	tl := buildTimeline(&in)
	out.Today, out.TodayEarlier, out.TodayMore = tl.items, tl.earlier, tl.more
	out.NextAfterToday = tl.nextAfterToday

	out.NextLikely, err = uc.likelyAlbums(ctx, rules, tl.nextScheduled)

	return err
}

// recentSendRuns reads one send source's runs of the last day, newest first,
// and how many of its runs started today — exact even when there were more
// today than the read holds.
func (uc *UseCase) recentSendRuns(ctx context.Context, source string, now, todayStart time.Time) ([]entity.TaskRun, int, error) {
	since := now.Add(-overviewRunWindow)
	if todayStart.Before(since) {
		since = todayStart // a 25-hour day, when the clocks go back
	}

	runs, total, err := uc.taskRuns.List(ctx, repo.TaskRunListQuery{Source: source, Since: since}, 0, overviewRunScan)
	if err != nil {
		return nil, 0, err
	}

	today := 0

	for i := range runs {
		if !runs[i].StartedAt.Before(todayStart) {
			today++
		}
	}

	// The read stopped while still inside today, so today has runs it
	// does not hold: count them.
	if total > len(runs) && today == len(runs) {
		_, today, err = uc.taskRuns.List(ctx, repo.TaskRunListQuery{Source: source, Since: todayStart}, 0, 1)
		if err != nil {
			return nil, 0, err
		}
	}

	return runs, today, nil
}

// likelyAlbums returns the albums the rule behind next most likely draws,
// with its id on each; none when there is no next scheduled send.
func (uc *UseCase) likelyAlbums(ctx context.Context, rules []entity.DeliveryRule, next *entity.TodayItem) ([]entity.LikelyAlbum, error) {
	out := []entity.LikelyAlbum{}
	if next == nil {
		return out, nil
	}

	for i := range rules {
		if rules[i].ID != next.RuleID {
			continue
		}

		plan, err := uc.planRuleDraw(ctx, &rules[i])
		if err != nil {
			return nil, err
		}

		for _, c := range topCandidates(&plan, overviewLikelyAlbums) {
			out = append(out, entity.LikelyAlbum{RuleID: next.RuleID, DrawCandidate: c})
		}

		break
	}

	return out, nil
}

// fillFailures lists the newest failed runs of the last week and counts
// them, and those of the last day.
func (uc *UseCase) fillFailures(ctx context.Context, out *entity.Overview, now time.Time) error {
	week := repo.TaskRunListQuery{Status: entity.TaskRunFailed, Since: now.Add(-overviewFailureWindow)}

	runs, total, err := uc.taskRuns.List(ctx, week, 0, overviewFailureLimit)
	if err != nil {
		return err
	}

	dayAgo := now.Add(-overviewRecentFailures)
	out.Failed7d = total
	out.Failures = make([]entity.RunFailure, 0, len(runs))

	for i := range runs {
		r := &runs[i]
		out.Failures = append(out.Failures, entity.RunFailure{
			ID: r.ID, Source: r.Source, Task: r.Task, Summary: r.Summary, Error: r.Error, StartedAt: r.StartedAt,
		})

		if !r.StartedAt.Before(dayAgo) {
			out.Failed24h++
		}
	}

	// Every failure listed is from the last day and the week has more, so
	// the last day may too: count them.
	if total > len(runs) && out.Failed24h == len(runs) {
		_, out.Failed24h, err = uc.taskRuns.List(ctx, repo.TaskRunListQuery{Status: entity.TaskRunFailed, Since: dayAgo}, 0, 1)
	}

	return err
}

// fillHealth reports the database, Discord, the last sync and alerts.
func (uc *UseCase) fillHealth(ctx context.Context, out *entity.Overview) error {
	interval, err := uc.appSettings.GetSyncInterval(ctx)
	if err != nil {
		return err
	}

	h := &out.Health
	h.DatabaseStatus, h.SyncInterval = uc.databaseStatus(ctx), interval
	h.DiscordConnected, h.DiscordUser = uc.discordStatus(ctx)

	if h.LastSyncAt, h.LastSyncStatus, err = uc.lastSync(ctx); err != nil {
		return err
	}

	if uc.alerts != nil {
		st, aerr := uc.alerts.Settings(ctx)
		if aerr != nil {
			return aerr
		}

		h.AlertsEnabled, h.AlertsChannelSet = st.Enabled, st.EffectiveChannelID != ""
	}

	return nil
}

// lastSync is when the newest sync run finished and how it went, whether or
// not it changed anything. The run log keeps 30 days; when it holds no sync
// the newest sync event stands in, with no status.
func (uc *UseCase) lastSync(ctx context.Context) (*time.Time, string, error) {
	runs, _, err := uc.taskRuns.List(ctx, repo.TaskRunListQuery{Source: entity.TaskRunSourceSync}, 0, 1)
	if err != nil {
		return nil, "", err
	}

	if len(runs) > 0 {
		at := runs[0].StartedAt
		if runs[0].FinishedAt != nil {
			at = *runs[0].FinishedAt
		}

		return &at, runs[0].Status, nil
	}

	at, err := uc.syncEvents.LatestAt(ctx)

	return at, "", err
}

// fillActivity fills the library totals, the week's daily series (from the
// same query the Stats page uses) and the newest sync events.
func (uc *UseCase) fillActivity(ctx context.Context, out *entity.Overview, day calendarDay) error {
	lib, err := uc.stats.Library(ctx)
	if err != nil {
		return err
	}

	s := day.start
	since := time.Date(s.Year(), s.Month(), s.Day()-(overviewDays-1), 0, 0, 0, 0, s.Location())

	sparse, err := uc.stats.Daily(ctx, since, out.TZ)
	if err != nil {
		return err
	}

	out.Daily = make([]entity.OverviewDay, 0, overviewDays)
	for _, d := range fillDays(sparse, since, overviewDays) {
		out.Daily = append(out.Daily, entity.OverviewDay{
			Date: d.Date, ScheduledSends: d.ScheduledSends, NewFiles: d.NewImages + d.NewVideos, FailedRuns: d.FailedRuns,
		})
	}

	out.Library = entity.OverviewLibrary{Albums: lib.Albums, Images: lib.Images, Videos: lib.Videos}
	out.Library.NewToday = out.Daily[len(out.Daily)-1].NewFiles

	if out.RecentEvents, err = uc.syncEvents.List(ctx, 0, overviewRecentEvents); err != nil {
		return err
	}

	if out.RecentEvents == nil {
		out.RecentEvents = []entity.SyncEvent{}
	}

	return nil
}

// ---------------------------------------------------------------------------
// The today timeline. Everything below is pure, so it is tested with a fixed
// clock.

// timelineInput is what the today timeline is built from.
type timelineInput struct {
	// rules are every delivery rule, disabled ones included: a run may
	// belong to a rule paused since.
	rules []entity.DeliveryRule
	// runs are the send runs of the last day or so, in any order. ranToday
	// counts all of today's, including any that runs does not hold.
	runs     []entity.TaskRun
	ranToday int
	now      time.Time
	day      calendarDay
	// started is when the bot's schedule timers started.
	started time.Time
}

// timeline is the today list and what the overview derives with it.
type timeline struct {
	// items are oldest first; earlier counts the runs of today left out of
	// them, more the fire times.
	items         []entity.TodayItem
	earlier, more int
	// nextAfterToday is the first fire from midnight on.
	nextAfterToday *entity.TodayItem
	// nextScheduled is the soonest fire of a scheduled (album) rule, today
	// or later.
	nextScheduled *entity.TodayItem
}

// buildTimeline merges what ran today with what is still due today.
func buildTimeline(in *timelineInput) timeline {
	past := pastToday(in.runs, in.rules, in.day.start)
	past = past[:min(len(past), overviewPastCap)]
	p := projectRules(in)

	items := make([]entity.TodayItem, 0, len(past)+len(p.upcoming))
	items = append(items, past...)
	items = append(items, p.upcoming...)
	sortTimeline(items)

	return timeline{
		items:          items,
		earlier:        max(in.ranToday-len(past), 0),
		more:           p.more,
		nextAfterToday: p.nextAfterToday,
		nextScheduled:  p.nextScheduled,
	}
}

// pastToday turns the runs that started today into timeline items matched to
// their rules, newest first.
func pastToday(runs []entity.TaskRun, rules []entity.DeliveryRule, start time.Time) []entity.TodayItem {
	items := make([]entity.TodayItem, 0, len(runs))

	for i := range runs {
		if runs[i].StartedAt.Before(start) {
			continue
		}

		items = append(items, runItem(&runs[i], matchRule(&runs[i], rules)))
	}

	sort.SliceStable(items, func(a, b int) bool { return items[a].At.After(items[b].At) })

	return items
}

// projection is what the enabled timed rules still have to do.
type projection struct {
	// upcoming are today's fires, soonest first, at most the cap; more
	// counts the rest of today's.
	upcoming []entity.TodayItem
	more     int
	// nextAfterToday and nextScheduled are as in timeline.
	nextAfterToday *entity.TodayItem
	nextScheduled  *entity.TodayItem
}

// projectRules walks every enabled timed rule's schedule to the end of today.
func projectRules(in *timelineInput) projection {
	var p projection

	anchors := timerAnchors(in.runs)
	total := 0

	for i := range in.rules {
		rule := &in.rules[i]

		spec, ok := timedSpec(rule)
		if !ok {
			continue
		}

		f := projectFires(spec, scheduleFrom(spec, rule, anchors[rule.ID], in.started, in.now), in.day.end, overviewUpcomingCap)
		total += f.count

		for _, at := range f.today {
			p.upcoming = append(p.upcoming, upcomingItem(rule, at))
		}

		if !f.after.IsZero() {
			after := upcomingItem(rule, f.after)
			p.nextAfterToday = sooner(p.nextAfterToday, &after)
		}

		if next := f.next(); rule.TriggerType == entity.TriggerScheduled && !next.IsZero() {
			item := upcomingItem(rule, next)
			p.nextScheduled = sooner(p.nextScheduled, &item)
		}
	}

	sortTimeline(p.upcoming)
	p.upcoming = p.upcoming[:min(len(p.upcoming), overviewUpcomingCap)]
	p.more = total - len(p.upcoming)

	return p
}

// timedSpec returns the schedule of a rule that is enabled and fires on one.
// A schedule that does not parse is skipped, as the bot's scheduler skips it.
func timedSpec(rule *entity.DeliveryRule) (schedulespec.Spec, bool) {
	if !rule.Enabled || !entity.TriggerFiresOnSchedule(rule.TriggerType) {
		return nil, false
	}

	spec, err := schedulespec.Parse(rule.SendInterval)

	return spec, err == nil
}

// fires is one rule's schedule from a given instant to the end of today.
type fires struct {
	// today holds the first few fire times before the end of today; count
	// counts all of them (up to maxCountedFires).
	today []time.Time
	count int
	// after is the first fire from the end of today on; zero when the
	// schedule never fires again, or counting gave up before reaching it.
	after time.Time
}

// next is the first fire, today or later; zero when there is none.
func (f *fires) next() time.Time {
	if len(f.today) > 0 {
		return f.today[0]
	}

	return f.after
}

// projectFires walks spec from from up to end, keeping the first limit fire
// times and counting the rest.
func projectFires(spec schedulespec.Spec, from, end time.Time, limit int) fires {
	var f fires

	t := spec.Next(from)
	for ; !t.IsZero() && t.Before(end); t = spec.Next(t) {
		if f.count == maxCountedFires {
			return f
		}

		if len(f.today) < limit {
			f.today = append(f.today, t)
		}

		f.count++
	}

	f.after = t

	return f
}

// scheduleFrom is the instant a rule's upcoming fires count from. A cron
// schedule fires on the wall clock, so that is simply now. A duration counts
// from when its timer last started, as the bot's scheduler does: the bot
// starting, the rule being saved (the scheduler restarts it within half a
// minute), or the rule's last timed send finishing, whichever came last.
// When even that puts the next tick in the past, the timer's state is not
// known and now is the best guess left.
func scheduleFrom(spec schedulespec.Spec, rule *entity.DeliveryRule, lastSend, started, now time.Time) time.Time {
	d, ok := schedulespec.Interval(spec)
	if !ok {
		return now
	}

	from := started
	if rule.UpdatedAt.After(from) {
		from = rule.UpdatedAt
	}

	if lastSend.After(from) {
		from = lastSend
	}

	if !from.Add(d).After(now) {
		return now
	}

	return from
}

// timerAnchors maps each rule to when its last timed send finished. Only a
// send the rule's timer fired records the rule's id, and only such a send
// moves the timer — a manual "send now" does not.
func timerAnchors(runs []entity.TaskRun) map[int64]time.Time {
	out := make(map[int64]time.Time)

	for i := range runs {
		id, ok := detailInt(runs[i].Detail, detailRuleID)
		if !ok {
			continue
		}

		end := runs[i].StartedAt
		if runs[i].FinishedAt != nil {
			end = *runs[i].FinishedAt
		}

		if end.After(out[id]) {
			out[id] = end
		}
	}

	return out
}

// matchRule finds the rule a send run belongs to: by the id the bot records,
// or for an older run by its task, which is the rule's name, among rules of
// the run's kind. A recorded id is trusted even when its rule is gone; a
// namesake is not the same rule.
func matchRule(run *entity.TaskRun, rules []entity.DeliveryRule) *entity.DeliveryRule {
	if id, ok := detailInt(run.Detail, detailRuleID); ok {
		for i := range rules {
			if rules[i].ID == id {
				return &rules[i]
			}
		}

		return nil
	}

	if run.Task == "" {
		return nil
	}

	trigger := sendTrigger(run.Source)
	for i := range rules {
		if rules[i].Name == run.Task && rules[i].TriggerType == trigger {
			return &rules[i]
		}
	}

	return nil
}

// runItem is a send run as a timeline item. A run no rule matches keeps its
// task as the name and whatever channel it recorded.
func runItem(run *entity.TaskRun, rule *entity.DeliveryRule) entity.TodayItem {
	item := entity.TodayItem{
		At:          run.StartedAt.UTC(),
		State:       runState(run.Status),
		RuleName:    run.Task,
		TriggerType: sendTrigger(run.Source),
		RunID:       run.ID,
		Summary:     run.Summary,
	}

	if rule != nil {
		item.RuleID, item.RuleName, item.ChannelID = rule.ID, rule.Name, rule.ChannelID
	}

	if ch := detailString(run.Detail, "channel_id"); ch != "" {
		item.ChannelID = ch
	}

	if item.TriggerType == entity.TriggerScheduled {
		item.AlbumName = detailString(run.Detail, "album_name")
	}

	return item
}

// upcomingItem is one of rule's fire times as a timeline item.
func upcomingItem(rule *entity.DeliveryRule, at time.Time) entity.TodayItem {
	return entity.TodayItem{
		At:          at.UTC(),
		State:       entity.TodayUpcoming,
		RuleID:      rule.ID,
		RuleName:    rule.Name,
		TriggerType: rule.TriggerType,
		ChannelID:   rule.ChannelID,
	}
}

// runState maps a run's status onto a timeline state.
func runState(status string) string {
	switch status {
	case entity.TaskRunSucceeded:
		return entity.TodayDone
	case entity.TaskRunFailed:
		return entity.TodayFailed
	default:
		return entity.TodayRunning
	}
}

// sendTrigger is the trigger type whose sends a run source records.
func sendTrigger(source string) string {
	if source == entity.TaskRunSourceDigest {
		return entity.TriggerDigest
	}

	return entity.TriggerScheduled
}

// sooner returns whichever of cur and cand comes first; cur may be nil.
func sooner(cur, cand *entity.TodayItem) *entity.TodayItem {
	if cur == nil || cand.At.Before(cur.At) {
		return cand
	}

	return cur
}

// sortTimeline orders items by time, then by rule.
func sortTimeline(items []entity.TodayItem) {
	sort.SliceStable(items, func(a, b int) bool {
		if !items[a].At.Equal(items[b].At) {
			return items[a].At.Before(items[b].At)
		}

		return items[a].RuleID < items[b].RuleID
	})
}

// detailInt reads a whole number from a run's detail. Detail read back from
// the database is decoded JSON, where every number is a float64.
func detailInt(detail map[string]any, key string) (int64, bool) {
	switch v := detail[key].(type) {
	case float64:
		return int64(v), true
	case int64:
		return v, true
	case int:
		return int64(v), true
	default:
		return 0, false
	}
}

// detailString reads a string from a run's detail, empty when it has none.
func detailString(detail map[string]any, key string) string {
	if s, ok := detail[key].(string); ok {
		return s
	}

	return ""
}
