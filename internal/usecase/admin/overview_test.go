package admin

import (
	"testing"
	"time"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
	"github.com/AaronCheng1996/sendmemes-discord-bot/pkg/schedulespec"
	"github.com/stretchr/testify/require"
)

// The timeline tests run on a fixed clock: 21:30 on 2026-12-12 in Taipei
// (UTC+8), which is 13:30 UTC. "Today" ends at 16:00 UTC.
func taipei(t *testing.T) *time.Location {
	t.Helper()

	loc, err := time.LoadLocation("Asia/Taipei")
	require.NoError(t, err)

	return loc
}

func at(t *testing.T, hour, minute int) time.Time {
	t.Helper()

	return time.Date(2026, 12, 12, hour, minute, 0, 0, taipei(t))
}

// timelineAt is an input with no runs, timers started long ago and now as
// given, read in UTC so a cron schedule runs on UTC like a server's would.
func timelineAt(t *testing.T, now time.Time, rules ...entity.DeliveryRule) *timelineInput {
	t.Helper()

	return &timelineInput{
		rules:   rules,
		now:     now.UTC(),
		day:     dayOf(now, taipei(t)),
		started: now.Add(-72 * time.Hour),
	}
}

// memesRule is a rule name two rules of different kinds share below.
const memesRule = "Memes"

func timed(id int64, trigger, interval string) entity.DeliveryRule {
	return entity.DeliveryRule{
		ID: id, Name: "rule " + interval, TriggerType: trigger, SendInterval: interval,
		ChannelID: "100", Enabled: true, UpdatedAt: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
	}
}

func times(items []entity.TodayItem) []time.Time {
	out := make([]time.Time, len(items))
	for i := range items {
		out[i] = items[i].At
	}

	return out
}

// "Today" ends at midnight in the caller's zone, not the server's: an hourly
// schedule on a UTC server has two fires left in a Taipei evening, and the
// third is tomorrow's first.
func TestTimelineEndsAtMidnightInTheZone(t *testing.T) {
	t.Parallel()

	hourly := timed(1, entity.TriggerScheduled, "0 * * * *")
	tl := buildTimeline(timelineAt(t, at(t, 21, 30), hourly))

	require.Equal(t, []time.Time{at(t, 22, 0).UTC(), at(t, 23, 0).UTC()}, times(tl.items))
	require.Zero(t, tl.more)

	for _, item := range tl.items {
		require.Equal(t, entity.TodayUpcoming, item.State)
		require.Equal(t, int64(1), item.RuleID)
		require.Equal(t, "100", item.ChannelID)
		require.Equal(t, entity.TriggerScheduled, item.TriggerType)
		require.Zero(t, item.RunID)
	}

	require.NotNil(t, tl.nextAfterToday)
	require.Equal(t, time.Date(2026, 12, 13, 0, 0, 0, 0, taipei(t)).UTC(), tl.nextAfterToday.At)
	require.Equal(t, at(t, 22, 0).UTC(), tl.nextScheduled.At)
}

// Disabled rules, event rules and schedules that do not parse add nothing.
func TestTimelineSkipsRulesThatDoNotFire(t *testing.T) {
	t.Parallel()

	off := timed(1, entity.TriggerScheduled, "0 * * * *")
	off.Enabled = false
	event := timed(2, entity.TriggerNewFiles, "")
	broken := timed(3, entity.TriggerScheduled, "sometimes")

	tl := buildTimeline(timelineAt(t, at(t, 21, 30), off, event, broken))

	require.Empty(t, tl.items)
	require.Nil(t, tl.nextAfterToday)
	require.Nil(t, tl.nextScheduled)
}

// Runs and fire times merge into one list in time order. A run carrying a
// rule id belongs to that rule even after a rename; an older run without one
// is matched by name among rules of its kind; a run whose rule is gone keeps
// its own name.
func TestTimelineMergesRunsAndFires(t *testing.T) {
	t.Parallel()

	memes := timed(1, entity.TriggerScheduled, "0 14 * * *") // 22:00 in Taipei
	memes.Name = memesRule
	digest := timed(2, entity.TriggerDigest, "0 15 * * *") // 23:00 in Taipei
	digest.Name = memesRule                                // a namesake of another kind
	renamed := timed(3, entity.TriggerScheduled, "0 0 1 1 *")
	renamed.Name, renamed.ChannelID = "Cats", "300"

	in := timelineAt(t, at(t, 21, 30), memes, digest, renamed)
	in.started = at(t, 0, 0)
	in.ranToday = 5
	in.runs = []entity.TaskRun{
		{
			ID: 10, Source: entity.TaskRunSourceScheduledSend, Task: "Old cats", Status: entity.TaskRunSucceeded,
			StartedAt: at(t, 9, 0), Summary: "Posted",
			Detail: map[string]any{"rule_id": float64(3), "album_name": "Tabby", "channel_id": "300"},
		},
		{
			ID: 11, Source: entity.TaskRunSourceScheduledSend, Task: memesRule, Status: entity.TaskRunFailed,
			StartedAt: at(t, 12, 0), Summary: "Scheduled send failed", Detail: map[string]any{"album_name": "Frogs"},
		},
		{ID: 12, Source: entity.TaskRunSourceDigest, Task: memesRule, Status: entity.TaskRunSucceeded, StartedAt: at(t, 8, 0)},
		{
			ID: 13, Source: entity.TaskRunSourceScheduledSend, Task: "Dogs", Status: entity.TaskRunSucceeded,
			StartedAt: at(t, 15, 0), Detail: map[string]any{"rule_id": float64(99), "channel_id": "900"},
		},
		{ID: 14, Source: entity.TaskRunSourceScheduledSend, Task: "channel 5", Status: entity.TaskRunRunning, StartedAt: at(t, 21, 29)},
		// Yesterday's run is not today's.
		{ID: 9, Source: entity.TaskRunSourceScheduledSend, Task: memesRule, Status: entity.TaskRunSucceeded, StartedAt: at(t, 0, 0).Add(-time.Minute)},
	}

	tl := buildTimeline(in)

	want := []entity.TodayItem{
		{At: at(t, 8, 0).UTC(), State: entity.TodayDone, RuleID: 2, RuleName: memesRule, TriggerType: entity.TriggerDigest, ChannelID: "100", RunID: 12},
		{At: at(t, 9, 0).UTC(), State: entity.TodayDone, RuleID: 3, RuleName: "Cats", TriggerType: entity.TriggerScheduled, ChannelID: "300", AlbumName: "Tabby", RunID: 10, Summary: "Posted"},
		{At: at(t, 12, 0).UTC(), State: entity.TodayFailed, RuleID: 1, RuleName: memesRule, TriggerType: entity.TriggerScheduled, ChannelID: "100", AlbumName: "Frogs", RunID: 11, Summary: "Scheduled send failed"},
		{At: at(t, 15, 0).UTC(), State: entity.TodayDone, RuleName: "Dogs", TriggerType: entity.TriggerScheduled, ChannelID: "900", RunID: 13},
		{At: at(t, 21, 29).UTC(), State: entity.TodayRunning, RuleName: "channel 5", TriggerType: entity.TriggerScheduled, RunID: 14},
		{At: at(t, 22, 0).UTC(), State: entity.TodayUpcoming, RuleID: 1, RuleName: memesRule, TriggerType: entity.TriggerScheduled, ChannelID: "100"},
		{At: at(t, 23, 0).UTC(), State: entity.TodayUpcoming, RuleID: 2, RuleName: memesRule, TriggerType: entity.TriggerDigest, ChannelID: "100"},
	}
	require.Equal(t, want, tl.items)
	require.Zero(t, tl.earlier)
	require.Zero(t, tl.more)

	// The digest's 23:00 is not an album send, so "likely next" is the
	// scheduled 22:00.
	require.Equal(t, int64(1), tl.nextScheduled.RuleID)
	require.Equal(t, at(t, 22, 0).UTC(), tl.nextScheduled.At)
}

// The soonest scheduled send may be tomorrow, behind a digest still due today.
func TestTimelineNextScheduledMayBeTomorrow(t *testing.T) {
	t.Parallel()

	digest := timed(1, entity.TriggerDigest, "45 13 * * *")   // 21:45 in Taipei
	morning := timed(2, entity.TriggerScheduled, "0 1 * * *") // 09:00 in Taipei

	tl := buildTimeline(timelineAt(t, at(t, 21, 30), digest, morning))

	require.Len(t, tl.items, 1)
	require.Equal(t, int64(2), tl.nextScheduled.RuleID)
	require.Equal(t, time.Date(2026, 12, 13, 9, 0, 0, 0, taipei(t)).UTC(), tl.nextScheduled.At)
	require.Equal(t, int64(2), tl.nextAfterToday.RuleID)
}

// A rule firing every minute is capped, the rest counted; so are a busy
// day's runs, newest kept.
func TestTimelineCaps(t *testing.T) {
	t.Parallel()

	now := at(t, 12, 0).Add(30 * time.Second)
	in := timelineAt(t, now, timed(1, entity.TriggerScheduled, "* * * * *"), timed(2, entity.TriggerScheduled, "1m"))

	for i := range 60 {
		in.runs = append(in.runs, entity.TaskRun{
			ID: int64(i + 1), Source: entity.TaskRunSourceScheduledSend, Task: "x", Status: entity.TaskRunSucceeded,
			StartedAt: at(t, 11, 0).Add(time.Duration(i) * time.Minute),
		})
	}

	in.ranToday = 75 // more today than the read held

	tl := buildTimeline(in)

	// 12:01 to 23:59 for the cron; 12:01:30 to 23:59:30 for the interval,
	// which counts from now: none of the runs carries its id.
	const perRule = 719

	require.Len(t, tl.items, overviewPastCap+overviewUpcomingCap)
	require.Equal(t, 2*perRule-overviewUpcomingCap, tl.more)
	require.Equal(t, 75-overviewPastCap, tl.earlier)

	// The newest runs are kept: the oldest listed started at 11:12.
	require.Equal(t, at(t, 11, 12).UTC(), tl.items[0].At)
	require.Equal(t, entity.TodayUpcoming, tl.items[overviewPastCap].State)
	require.Equal(t, at(t, 12, 1).UTC(), tl.items[overviewPastCap].At)
}

// A duration schedule counts from when its timer last started — the end of
// its last timed send here — not from now; a manual send does not move it.
func TestTimelineAnchorsADurationAtItsLastSend(t *testing.T) {
	t.Parallel()

	sixHourly := timed(7, entity.TriggerScheduled, "6h")
	in := timelineAt(t, at(t, 13, 30), sixHourly)

	finished := at(t, 10, 0)
	in.runs = []entity.TaskRun{
		{
			Source: entity.TaskRunSourceScheduledSend, Task: sixHourly.Name, Status: entity.TaskRunSucceeded,
			StartedAt: finished.Add(-time.Minute), FinishedAt: &finished, Detail: map[string]any{"rule_id": float64(7)},
		},
		// A manual send in the rule's name, later, carries no id.
		{Source: entity.TaskRunSourceScheduledSend, Task: sixHourly.Name, Status: entity.TaskRunSucceeded, StartedAt: at(t, 12, 0)},
	}

	tl := buildTimeline(in)

	require.Equal(t, []time.Time{
		at(t, 9, 59).UTC(), at(t, 12, 0).UTC(), // the runs
		at(t, 16, 0).UTC(), at(t, 22, 0).UTC(), // the fires
	}, times(tl.items))
	require.Equal(t, time.Date(2026, 12, 13, 4, 0, 0, 0, taipei(t)).UTC(), tl.nextAfterToday.At)
}

func TestScheduleFrom(t *testing.T) {
	t.Parallel()

	now := at(t, 13, 30)
	longAgo := now.Add(-72 * time.Hour)

	sixHours, err := schedulespec.Parse("6h")
	require.NoError(t, err)

	cron, err := schedulespec.Parse("0 9 * * *")
	require.NoError(t, err)

	tests := []struct {
		name                     string
		spec                     schedulespec.Spec
		saved, lastSend, started time.Time
		want                     time.Time
	}{
		{name: "cron runs on the clock", spec: cron, saved: longAgo, lastSend: at(t, 9, 0), started: longAgo, want: now},
		{name: "last send", spec: sixHours, saved: longAgo, lastSend: at(t, 10, 0), started: longAgo, want: at(t, 10, 0)},
		{name: "bot start", spec: sixHours, saved: longAgo, lastSend: at(t, 10, 0), started: at(t, 11, 0), want: at(t, 11, 0)},
		{name: "rule saved", spec: sixHours, saved: at(t, 12, 0), lastSend: at(t, 10, 0), started: longAgo, want: at(t, 12, 0)},
		{name: "never sent", spec: sixHours, saved: longAgo, started: at(t, 9, 0), want: at(t, 9, 0)},
		{name: "stale: the tick would be past", spec: sixHours, saved: longAgo, lastSend: at(t, 2, 0), started: longAgo, want: now},
	}

	for _, tc := range tests {
		rule := &entity.DeliveryRule{UpdatedAt: tc.saved}
		require.Equal(t, tc.want, scheduleFrom(tc.spec, rule, tc.lastSend, tc.started, now), tc.name)
	}
}

// Counting stops at maxCountedFires, leaving the first fire after today
// unknown rather than walking a pathological schedule to midnight.
func TestProjectFiresGivesUp(t *testing.T) {
	t.Parallel()

	spec, err := schedulespec.Parse("100ms")
	require.NoError(t, err)

	start := at(t, 0, 0)
	f := projectFires(spec, start, start.Add(24*time.Hour), 3)

	require.Equal(t, maxCountedFires, f.count)
	require.Len(t, f.today, 3)
	require.True(t, f.after.IsZero())
	require.Equal(t, start.Add(100*time.Millisecond), f.next())
}

// A schedule that never fires again has no next fire at all.
func TestProjectFiresNever(t *testing.T) {
	t.Parallel()

	spec, err := schedulespec.Parse("0 0 30 2 *")
	require.NoError(t, err)

	f := projectFires(spec, at(t, 0, 0), at(t, 0, 0).Add(24*time.Hour), 3)

	require.Zero(t, f.count)
	require.True(t, f.next().IsZero())
}
