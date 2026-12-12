package usecase_test

import (
	"context"
	"testing"
	"time"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

// expectStatsQueries programs every StatsRepo call GetStats makes besides
// Daily, returning empty results.
func expectStatsQueries(m adminMocks) {
	m.stats.EXPECT().Library(gomock.Any()).Return(entity.LibraryTotals{}, nil)
	m.stats.EXPECT().Folders(gomock.Any()).Return([]entity.FolderStats{}, nil)
	m.stats.EXPECT().TopRated(gomock.Any(), 10).Return([]entity.AlbumStat{}, nil)
	m.stats.EXPECT().LeastRecentlySent(gomock.Any(), 10).Return([]entity.AlbumStat{}, nil)
	m.stats.EXPECT().SendModes(gomock.Any()).Return(map[string]int{}, nil)
}

func TestGetStatsBuildsTheReport(t *testing.T) {
	t.Parallel()

	uc, m := adminUseCase(t)
	ctx := context.Background()

	taipei, err := time.LoadLocation("Asia/Taipei")
	require.NoError(t, err)

	now := time.Now().In(taipei)
	today := now.Format("2006-01-02")
	twoDaysAgo := time.Date(now.Year(), now.Month(), now.Day()-2, 0, 0, 0, 0, taipei)

	library := entity.LibraryTotals{Albums: 23, MissingAlbums: 1, Images: 5610, Videos: 393, Bytes: 7_004_000_000, DeletedFiles: 4}
	folders := []entity.FolderStats{{Path: "梗圖", Albums: 12, Images: 5000, Videos: 300, Bytes: 6_000_000_000}}
	sent := time.Now().Add(-time.Hour)
	top := []entity.AlbumStat{{AlbumID: 1, AlbumName: "a", PositiveRating: 3, MediaCount: 100, LastSentAt: &sent}}
	least := []entity.AlbumStat{{AlbumID: 2, AlbumName: "b"}}

	m.stats.EXPECT().Library(ctx).Return(library, nil)
	m.stats.EXPECT().Folders(ctx).Return(folders, nil)
	m.stats.EXPECT().Daily(ctx, gomock.Any(), "Asia/Taipei").DoAndReturn(
		func(_ context.Context, since time.Time, _ string) ([]entity.DailyStats, error) {
			// The window starts at local midnight days-1 days ago.
			require.True(t, since.Equal(twoDaysAgo), "since = %v, want %v", since, twoDaysAgo)

			return []entity.DailyStats{
				{Date: "1999-01-01", NewImages: 99}, // outside the window: dropped
				{Date: today, NewImages: 7, NewVideos: 1, ScheduledSends: 2, SyncRuns: 24, FailedRuns: 1},
			}, nil
		})
	m.stats.EXPECT().TopRated(ctx, 10).Return(top, nil)
	m.stats.EXPECT().LeastRecentlySent(ctx, 10).Return(least, nil)
	m.stats.EXPECT().SendModes(ctx).Return(map[string]int{"Random": 20, "Video": 1}, nil)

	got, err := uc.GetStats(ctx, 3, "Asia/Taipei")
	require.NoError(t, err)

	require.Equal(t, 3, got.Days)
	require.Equal(t, "Asia/Taipei", got.TZ)
	require.WithinDuration(t, time.Now(), got.GeneratedAt, time.Minute)
	require.Equal(t, library, got.Library)
	require.Equal(t, folders, got.Folders)
	require.Equal(t, top, got.TopRated)
	require.Equal(t, least, got.LeastRecentlySent)

	require.Equal(t, []entity.DailyStats{
		{Date: twoDaysAgo.Format("2006-01-02")},
		{Date: twoDaysAgo.AddDate(0, 0, 1).Format("2006-01-02")},
		{Date: today, NewImages: 7, NewVideos: 1, ScheduledSends: 2, SyncRuns: 24, FailedRuns: 1},
	}, got.Daily)

	// Every mode is listed, so a chart keeps the same bars from day to day.
	require.Equal(t, map[string]int{"Random": 20, "Order": 0, "Single": 0, "Video": 1, "Custom": 0}, got.SendModes)
}

func TestGetStatsDefaultsAndClamps(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		days, wantDays int
		tz, wantTZ     string
	}{
		{days: 0, wantDays: 30, tz: "", wantTZ: "UTC"},
		{days: -4, wantDays: 30, tz: " UTC ", wantTZ: "UTC"},
		{days: 1, wantDays: 1, tz: "Europe/Berlin", wantTZ: "Europe/Berlin"},
		{days: 1000, wantDays: 365, tz: "America/New_York", wantTZ: "America/New_York"},
	} {
		uc, m := adminUseCase(t)
		expectStatsQueries(m)
		m.stats.EXPECT().Daily(gomock.Any(), gomock.Any(), tc.wantTZ).Return(nil, nil)

		got, err := uc.GetStats(context.Background(), tc.days, tc.tz)
		require.NoError(t, err)
		require.Equal(t, tc.wantDays, got.Days)
		require.Len(t, got.Daily, tc.wantDays)
		require.Equal(t, tc.wantTZ, got.TZ)

		// Consecutive, oldest first, ending today in the zone.
		loc, err := time.LoadLocation(tc.wantTZ)
		require.NoError(t, err)
		require.Equal(t, time.Now().In(loc).Format("2006-01-02"), got.Daily[len(got.Daily)-1].Date)

		for i := 1; i < len(got.Daily); i++ {
			require.Less(t, got.Daily[i-1].Date, got.Daily[i].Date)
		}
	}
}

// A zone the server cannot resolve is rejected before any query runs.
func TestGetStatsInvalidTimeZone(t *testing.T) {
	t.Parallel()

	for _, tz := range []string{"Mars/Olympus_Mons", "Local", "local", "+08:00"} {
		uc, _ := adminUseCase(t)

		_, err := uc.GetStats(context.Background(), 30, tz)
		require.ErrorIs(t, err, entity.ErrInvalidTimeZone, tz)
	}
}

func TestGetStatsRepoError(t *testing.T) {
	t.Parallel()

	uc, m := adminUseCase(t)
	m.stats.EXPECT().Library(gomock.Any()).Return(entity.LibraryTotals{}, errBoom)

	_, err := uc.GetStats(context.Background(), 30, "UTC")
	require.ErrorIs(t, err, errBoom)
}

func TestGetStatsRollsFoldersUpToTheFirstLevelThatSplits(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		rows []entity.FolderStats
		want []entity.FolderStats
	}{
		{
			name: "several roots: one group per root",
			rows: []entity.FolderStats{
				{Path: "梗圖/Vtuber", Albums: 1, Images: 500, Videos: 20, Bytes: 3},
				{Path: "梗圖/動漫遊戲/麥塊", Albums: 1, Images: 60, Videos: 8, Bytes: 1},
				{Path: "麥塊/城堡", Albums: 1, Images: 30, Videos: 1, Bytes: 1},
			},
			want: []entity.FolderStats{
				{Path: "梗圖", Albums: 2, Images: 560, Videos: 28, Bytes: 4},
				{Path: "麥塊", Albums: 1, Images: 30, Videos: 1, Bytes: 1},
			},
		},
		{
			name: "one root: the folders inside it, unknown paths apart",
			rows: []entity.FolderStats{
				{Path: "Album/Game/a", Albums: 1, Images: 10},
				{Path: "Album/Game/b", Albums: 1, Images: 5},
				{Path: "Album/Crawler/c", Albums: 1, Images: 40},
				{Path: entity.StatsFolderNone, Albums: 2, Images: 1},
			},
			want: []entity.FolderStats{
				{Path: "Album/Crawler", Albums: 1, Images: 40},
				{Path: "Album/Game", Albums: 2, Images: 15},
				{Path: entity.StatsFolderNone, Albums: 2, Images: 1},
			},
		},
		{
			name: "albums straight under one root: one group per album",
			rows: []entity.FolderStats{
				{Path: "media/日常", Albums: 1, Images: 3},
				{Path: "media/美食", Albums: 1, Images: 3},
			},
			want: []entity.FolderStats{
				{Path: "media/日常", Albums: 1, Images: 3},
				{Path: "media/美食", Albums: 1, Images: 3},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			uc, m := adminUseCase(t)
			m.stats.EXPECT().Library(gomock.Any()).Return(entity.LibraryTotals{}, nil)
			m.stats.EXPECT().Folders(gomock.Any()).Return(tt.rows, nil)
			m.stats.EXPECT().Daily(gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, nil)
			m.stats.EXPECT().TopRated(gomock.Any(), 10).Return([]entity.AlbumStat{}, nil)
			m.stats.EXPECT().LeastRecentlySent(gomock.Any(), 10).Return([]entity.AlbumStat{}, nil)
			m.stats.EXPECT().SendModes(gomock.Any()).Return(map[string]int{}, nil)

			got, err := uc.GetStats(context.Background(), 1, "UTC")
			require.NoError(t, err)
			require.Equal(t, tt.want, got.Folders)
		})
	}
}
