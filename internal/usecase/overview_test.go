package usecase_test

import (
	"context"
	"testing"
	"time"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/repo"
	adminuc "github.com/AaronCheng1996/sendmemes-discord-bot/internal/usecase/admin"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

// overviewMocks are every collaborator GetOverview reads.
type overviewMocks struct {
	rules       *MockRules
	imagesUC    *MockImages
	taskRuns    *MockTaskRuns
	appSettings *MockAppSettings
	syncEvents  *MockSyncEventsRepo
	system      *MockSystemRepo
	stats       *MockStatsRepo
	runtime     *MockAdminRuntime
	alerts      *MockAlerts
}

func overviewUseCase(t *testing.T) (*adminuc.UseCase, overviewMocks) {
	t.Helper()

	ctrl := gomock.NewController(t)
	m := overviewMocks{
		rules:       NewMockRules(ctrl),
		imagesUC:    NewMockImages(ctrl),
		taskRuns:    NewMockTaskRuns(ctrl),
		appSettings: NewMockAppSettings(ctrl),
		syncEvents:  NewMockSyncEventsRepo(ctrl),
		system:      NewMockSystemRepo(ctrl),
		stats:       NewMockStatsRepo(ctrl),
		runtime:     NewMockAdminRuntime(ctrl),
		alerts:      NewMockAlerts(ctrl),
	}

	uc := adminuc.New(
		NewMockAlbumsRepo(ctrl), NewMockImagesRepo(ctrl), m.imagesUC, m.rules,
		m.appSettings, NewMockAdminAuditRepo(ctrl), m.syncEvents, m.taskRuns,
		m.system, m.stats, m.runtime, NewMockJobs(ctrl), entity.AlbumSendModeRandom,
		adminuc.WithAlerts(m.alerts),
	)

	return uc, m
}

// expectHealth programs the health and activity reads with fixed answers.
func expectHealth(m overviewMocks, alerts entity.AlertSettings) {
	m.appSettings.EXPECT().GetSyncInterval(gomock.Any()).Return("1h", nil)
	m.system.EXPECT().Ping(gomock.Any()).Return(nil)
	m.runtime.EXPECT().GetDiscordStatus(gomock.Any()).Return(true, "memebot")
	m.alerts.EXPECT().Settings(gomock.Any()).Return(alerts, nil)
	m.stats.EXPECT().Library(gomock.Any()).Return(entity.LibraryTotals{Albums: 23, MissingAlbums: 2, Images: 5610, Videos: 393}, nil)
	m.syncEvents.EXPECT().List(gomock.Any(), 0, 5).Return(nil, nil)
}

// todayIn is midnight starting today in loc, and a moment just before now
// that is still today.
func todayIn(t *testing.T, tz string) (start, recent time.Time) {
	t.Helper()

	loc, err := time.LoadLocation(tz)
	require.NoError(t, err)

	now := time.Now().In(loc)
	start = time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)

	recent = now.Add(-time.Second)
	if recent.Before(start) {
		recent = start
	}

	return start, recent
}

// expectPageRuns answers the run-log reads of TestGetOverviewBuildsThePage:
// one scheduled send today, no digest, a sync that finished at finished and
// nine failures in the week, one of them in the last day.
func expectPageRuns(t *testing.T, m overviewMocks, recent, finished time.Time) {
	t.Helper()

	m.taskRuns.EXPECT().List(gomock.Any(), gomock.Any(), 0, gomock.Any()).AnyTimes().DoAndReturn(
		func(_ context.Context, q repo.TaskRunListQuery, _, limit int) ([]entity.TaskRun, int, error) {
			switch {
			case q.Source == entity.TaskRunSourceScheduledSend:
				require.WithinDuration(t, time.Now().Add(-24*time.Hour), q.Since, time.Minute)
				require.Equal(t, 200, limit)

				return []entity.TaskRun{{
					ID: 77, Source: q.Source, Task: "Memes", Status: entity.TaskRunSucceeded, StartedAt: recent,
					Summary: `Posted "Frogs" to 42`, Detail: map[string]any{"rule_id": float64(4), "album_name": "Frogs", "channel_id": "42"},
				}}, 1, nil
			case q.Source == entity.TaskRunSourceDigest:
				return nil, 0, nil
			case q.Source == entity.TaskRunSourceSync:
				require.Equal(t, 1, limit)

				return []entity.TaskRun{{Source: q.Source, Status: entity.TaskRunSucceeded, StartedAt: finished.Add(-time.Minute), FinishedAt: &finished}}, 300, nil
			case q.Status == entity.TaskRunFailed:
				require.WithinDuration(t, time.Now().Add(-7*24*time.Hour), q.Since, time.Minute)
				require.Equal(t, 5, limit)

				return []entity.TaskRun{
					{ID: 9, Source: "crawler", Task: "artist", Status: entity.TaskRunFailed, Summary: "Crawl failed", Error: "403\nForbidden", StartedAt: time.Now().Add(-2 * time.Hour)},
					{ID: 8, Source: entity.TaskRunSourceSync, Status: entity.TaskRunFailed, StartedAt: time.Now().Add(-72 * time.Hour)},
				}, 9, nil
			}

			t.Fatalf("unexpected task-run query %+v", q)

			return nil, 0, nil
		})
}

// expectWeek checks that the daily series starts at midnight six days before
// start, and answers with activity on start's day only.
func expectWeek(t *testing.T, m overviewMocks, start time.Time) (sixDaysAgo time.Time, today string) {
	t.Helper()

	sixDaysAgo = time.Date(start.Year(), start.Month(), start.Day()-6, 0, 0, 0, 0, start.Location())
	today = start.Format("2006-01-02")

	m.stats.EXPECT().Daily(gomock.Any(), gomock.Any(), start.Location().String()).DoAndReturn(
		func(_ context.Context, since time.Time, _ string) ([]entity.DailyStats, error) {
			require.True(t, since.Equal(sixDaysAgo), "since = %v, want %v", since, sixDaysAgo)

			return []entity.DailyStats{{Date: today, NewImages: 7, NewVideos: 1, ScheduledSends: 2, SyncRuns: 24, FailedRuns: 1}}, nil
		})

	return sixDaysAgo, today
}

func TestGetOverviewBuildsThePage(t *testing.T) {
	t.Parallel()

	uc, m := overviewUseCase(t)
	ctx := context.Background()
	start, recent := todayIn(t, "Asia/Taipei")

	filter := entity.AlbumPathFilter{Mode: entity.AlbumFilterInclude, Paths: []string{"Media"}}
	m.rules.EXPECT().List(ctx).Return([]entity.DeliveryRule{
		{
			ID: 4, Name: "Memes", TriggerType: entity.TriggerScheduled, SendInterval: "* * * * *", ChannelID: "42",
			HistorySize: 3, Selection: entity.SelectionRating, AlbumFilter: filter, Enabled: true,
		},
		{ID: 5, Name: "News", TriggerType: entity.TriggerNewAlbum, ChannelID: "43", Enabled: true},
	}, nil)

	finished := time.Now().Add(-time.Hour)
	expectPageRuns(t, m, recent, finished)

	m.imagesUC.EXPECT().PlanScheduledDraw(ctx, 3, filter, entity.SelectionRating, entity.AlbumSendMode("")).Return(entity.DrawPlan{InScope: 5, Pool: pool(5)}, nil)

	expectHealth(m, entity.AlertSettings{Enabled: true})

	sixDaysAgo, today := expectWeek(t, m, start)

	got, err := uc.GetOverview(ctx, "Asia/Taipei")
	require.NoError(t, err)

	require.Equal(t, "Asia/Taipei", got.TZ)
	require.WithinDuration(t, time.Now(), got.GeneratedAt, time.Minute)

	require.NotEmpty(t, got.Today)
	require.Equal(t, entity.TodayItem{
		At: recent.UTC(), State: entity.TodayDone, RuleID: 4, RuleName: "Memes", TriggerType: entity.TriggerScheduled,
		ChannelID: "42", AlbumName: "Frogs", RunID: 77, Summary: `Posted "Frogs" to 42`,
	}, got.Today[0])

	for _, item := range got.Today[1:] {
		require.Equal(t, entity.TodayUpcoming, item.State)
		require.Equal(t, int64(4), item.RuleID, "only the scheduled rule fires on a schedule")
	}

	require.LessOrEqual(t, len(got.Today), 1+48)
	require.NotNil(t, got.NextAfterToday)

	require.Len(t, got.NextLikely, 3)
	require.Equal(t, entity.LikelyAlbum{RuleID: 4, DrawCandidate: pool(5)[0]}, got.NextLikely[0])

	require.Equal(t, 9, got.Failed7d)
	require.Equal(t, 1, got.Failed24h)
	require.Len(t, got.Failures, 2)
	require.Equal(t, entity.RunFailure{
		ID: 9, Source: "crawler", Task: "artist", Summary: "Crawl failed", Error: "403\nForbidden", StartedAt: got.Failures[0].StartedAt,
	}, got.Failures[0])

	require.Equal(t, entity.OverviewHealth{
		DatabaseStatus: "ok", DiscordConnected: true, DiscordUser: "memebot", LastSyncAt: &finished,
		LastSyncStatus: entity.TaskRunSucceeded, SyncInterval: "1h", AlertsEnabled: true, AlertsChannelSet: false,
	}, got.Health)

	require.Equal(t, entity.OverviewLibrary{Albums: 23, Images: 5610, Videos: 393, NewToday: 8}, got.Library)
	require.Len(t, got.Daily, 7)
	require.Equal(t, sixDaysAgo.Format("2006-01-02"), got.Daily[0].Date)
	require.Equal(t, entity.OverviewDay{Date: today, ScheduledSends: 2, NewFiles: 8, FailedRuns: 1}, got.Daily[6])
	require.NotNil(t, got.RecentEvents)
	require.Empty(t, got.RecentEvents)
}

// When a read holds fewer runs than its window has, the counts still come out
// exact: today's sends and the last day's failures are counted separately.
func TestGetOverviewCountsPastWhatItReads(t *testing.T) {
	t.Parallel()

	uc, m := overviewUseCase(t)
	ctx := context.Background()
	start, recent := todayIn(t, "UTC")

	m.rules.EXPECT().List(ctx).Return(nil, nil)

	busy := make([]entity.TaskRun, 200)
	for i := range busy {
		busy[i] = entity.TaskRun{ID: int64(1000 - i), Source: entity.TaskRunSourceScheduledSend, Task: "channel 1", Status: entity.TaskRunSucceeded, StartedAt: recent}
	}

	failures := make([]entity.TaskRun, 5)
	for i := range failures {
		failures[i] = entity.TaskRun{ID: int64(50 - i), Source: "crawler", Status: entity.TaskRunFailed, StartedAt: time.Now().Add(-time.Minute)}
	}

	m.taskRuns.EXPECT().List(ctx, gomock.Any(), 0, gomock.Any()).AnyTimes().DoAndReturn(
		func(_ context.Context, q repo.TaskRunListQuery, _, limit int) ([]entity.TaskRun, int, error) {
			switch {
			case q.Source == entity.TaskRunSourceScheduledSend && q.Since.Equal(start):
				require.Equal(t, 1, limit)

				return busy[:1], 230, nil
			case q.Source == entity.TaskRunSourceScheduledSend:
				return busy, 250, nil
			case q.Source == entity.TaskRunSourceDigest, q.Source == entity.TaskRunSourceSync:
				return nil, 0, nil
			case q.Status == entity.TaskRunFailed && limit == 1:
				require.WithinDuration(t, time.Now().Add(-24*time.Hour), q.Since, time.Minute)

				return failures[:1], 12, nil
			case q.Status == entity.TaskRunFailed:
				return failures, 40, nil
			}

			t.Fatalf("unexpected task-run query %+v", q)

			return nil, 0, nil
		})

	lastEvent := time.Now().Add(-3 * time.Hour)
	m.syncEvents.EXPECT().LatestAt(ctx).Return(&lastEvent, nil)
	expectHealth(m, entity.AlertSettings{Enabled: true, EffectiveChannelID: "77"})
	m.stats.EXPECT().Daily(ctx, gomock.Any(), "UTC").Return(nil, nil)

	got, err := uc.GetOverview(ctx, "")
	require.NoError(t, err)

	require.Equal(t, "UTC", got.TZ, "an empty zone is UTC, as for the stats")
	require.Len(t, got.Today, 48)
	require.Equal(t, 230-48, got.TodayEarlier)
	require.Zero(t, got.TodayMore)
	require.Nil(t, got.NextAfterToday)
	require.NotNil(t, got.NextLikely)
	require.Empty(t, got.NextLikely)

	require.Equal(t, 40, got.Failed7d)
	require.Equal(t, 12, got.Failed24h)
	require.Len(t, got.Failures, 5)

	require.Equal(t, &lastEvent, got.Health.LastSyncAt, "no sync run in the log: the newest event stands in")
	require.Empty(t, got.Health.LastSyncStatus)
	require.True(t, got.Health.AlertsChannelSet)
}

// A zone the server cannot resolve is rejected before any query runs.
func TestGetOverviewInvalidTimeZone(t *testing.T) {
	t.Parallel()

	for _, tz := range []string{"Mars/Olympus_Mons", "Local"} {
		uc, _ := overviewUseCase(t)

		_, err := uc.GetOverview(context.Background(), tz)
		require.ErrorIs(t, err, entity.ErrInvalidTimeZone, tz)
	}
}

func TestGetOverviewRepoError(t *testing.T) {
	t.Parallel()

	uc, m := overviewUseCase(t)
	m.rules.EXPECT().List(gomock.Any()).Return(nil, errBoom)

	_, err := uc.GetOverview(context.Background(), "UTC")
	require.ErrorIs(t, err, errBoom)
}
