package usecase_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
	adminuc "github.com/AaronCheng1996/sendmemes-discord-bot/internal/usecase/admin"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

// adminMocks holds the admin use case's collaborators that its tests program.
type adminMocks struct {
	albums   *MockAlbumsRepo
	rules    *MockRules
	imagesUC *MockImages
	audit    *MockAdminAuditRepo
	stats    *MockStatsRepo
}

func adminUseCase(t *testing.T) (*adminuc.UseCase, adminMocks) {
	t.Helper()

	ctrl := gomock.NewController(t)
	m := adminMocks{
		albums:   NewMockAlbumsRepo(ctrl),
		rules:    NewMockRules(ctrl),
		imagesUC: NewMockImages(ctrl),
		audit:    NewMockAdminAuditRepo(ctrl),
		stats:    NewMockStatsRepo(ctrl),
	}

	uc := adminuc.New(
		m.albums, NewMockImagesRepo(ctrl), m.imagesUC, m.rules,
		NewMockAppSettings(ctrl), m.audit, NewMockSyncEventsRepo(ctrl), NewMockTaskRuns(ctrl),
		NewMockSystemRepo(ctrl), m.stats, NewMockAdminRuntime(ctrl), NewMockJobs(ctrl), entity.AlbumSendModeRandom,
	)

	return uc, m
}

func TestPreviewScheduleDuration(t *testing.T) {
	t.Parallel()

	uc, _ := adminUseCase(t)

	before := time.Now().Truncate(time.Second)
	got := uc.PreviewSchedule(" 6h ", 3)

	require.True(t, got.Valid)
	require.Empty(t, got.Error)
	require.Equal(t, "every 6h", got.Description)
	require.Len(t, got.NextRuns, 3)
	require.WithinDuration(t, before.Add(6*time.Hour), got.NextRuns[0], 2*time.Second)
	require.Equal(t, 6*time.Hour, got.NextRuns[1].Sub(got.NextRuns[0]))
	require.Equal(t, 6*time.Hour, got.NextRuns[2].Sub(got.NextRuns[1]))
	require.Zero(t, got.NextRuns[0].Nanosecond(), "previews count from whole seconds")
}

func TestPreviewScheduleCron(t *testing.T) {
	t.Parallel()

	uc, _ := adminUseCase(t)

	got := uc.PreviewSchedule("0 9 * * *", 2)

	require.True(t, got.Valid)
	require.Equal(t, "at 09:00 every day", got.Description)
	require.Len(t, got.NextRuns, 2)

	for _, run := range got.NextRuns {
		require.Equal(t, 9, run.Hour())
		require.Zero(t, run.Minute())
	}

	require.Equal(t, 24*time.Hour, got.NextRuns[1].Sub(got.NextRuns[0]))
}

// A half-typed interval is an answer, not an error, and next_runs stays a list.
func TestPreviewScheduleInvalid(t *testing.T) {
	t.Parallel()

	uc, _ := adminUseCase(t)

	for _, in := range []string{"", "0 9 * *", "every tuesday", "-5m"} {
		got := uc.PreviewSchedule(in, 5)
		require.False(t, got.Valid, in)
		require.NotEmpty(t, got.Error, in)
		require.Empty(t, got.Description, in)
		require.NotNil(t, got.NextRuns, in)
		require.Empty(t, got.NextRuns, in)
	}
}

func TestPreviewScheduleClampsCount(t *testing.T) {
	t.Parallel()

	uc, _ := adminUseCase(t)

	for count, want := range map[int]int{0: 5, -3: 5, 1: 1, 20: 20, 21: 20, 500: 20} {
		require.Len(t, uc.PreviewSchedule("1h", count).NextRuns, want, count)
	}
}

func pool(n int) []entity.DrawCandidate {
	out := make([]entity.DrawCandidate, n)
	for i := range out {
		out[i] = entity.DrawCandidate{AlbumID: i + 1, AlbumName: fmt.Sprint("album ", i+1), Probability: 1 / float64(n)}
	}

	return out
}

func TestPreviewRuleScheduled(t *testing.T) {
	t.Parallel()

	uc, m := adminUseCase(t)
	ctx := context.Background()
	filter := entity.AlbumPathFilter{Mode: entity.AlbumFilterExclude, Paths: []string{"Media/Crawler"}}

	m.rules.EXPECT().Get(ctx, int64(4)).Return(entity.DeliveryRule{
		ID: 4, TriggerType: entity.TriggerScheduled, SendInterval: "0 */12 * * *",
		HistorySize: 2, Selection: entity.SelectionRating, AlbumFilter: filter,
		SendMode: entity.AlbumSendModeVideo,
	}, nil)

	recent := []entity.RecentSend{{AlbumID: 30, AlbumName: "x", LastSentAt: time.Now()}}
	m.imagesUC.EXPECT().PlanScheduledDraw(ctx, 2, filter, entity.SelectionRating, entity.AlbumSendModeVideo).Return(entity.DrawPlan{
		InScope: 27, Recent: recent, Pool: pool(25),
	}, nil)

	got, err := uc.PreviewRule(ctx, 4, 3)
	require.NoError(t, err)

	require.Equal(t, int64(4), got.RuleID)
	require.Equal(t, entity.TriggerScheduled, got.TriggerType)
	require.Equal(t, entity.SelectionRating, got.Selection)
	require.Len(t, got.NextRuns, 3)
	require.Empty(t, got.IntervalError)
	require.Equal(t, 27, got.AlbumsInScope)
	require.Equal(t, 25, got.EligibleAlbums)
	require.Equal(t, recent, got.Recent)
	require.Len(t, got.Candidates, 20, "the listing is capped; the odds are not renormalized")
	require.Equal(t, 1, got.Candidates[0].AlbumID)
}

// When the window covers the whole scope nothing is eligible, and the
// candidates are the fallback pool the reset window draws from.
func TestPreviewRuleFallbackPool(t *testing.T) {
	t.Parallel()

	uc, m := adminUseCase(t)
	ctx := context.Background()

	m.rules.EXPECT().Get(ctx, int64(1)).Return(entity.DeliveryRule{
		ID: 1, TriggerType: entity.TriggerScheduled, SendInterval: "6h", HistorySize: 10, Selection: entity.SelectionUniform,
	}, nil)
	m.imagesUC.EXPECT().PlanScheduledDraw(ctx, 10, entity.AlbumPathFilter{}, entity.SelectionUniform, entity.AlbumSendMode("")).Return(entity.DrawPlan{
		InScope: 3, Pool: pool(3), Fallback: true,
	}, nil)

	got, err := uc.PreviewRule(ctx, 1, 0)
	require.NoError(t, err)

	require.Len(t, got.NextRuns, 5, "count defaults to 5")
	require.Equal(t, 3, got.AlbumsInScope)
	require.Equal(t, 0, got.EligibleAlbums)
	require.Len(t, got.Candidates, 3)
	require.NotNil(t, got.Recent)
}

// An event rule draws nothing: only its scope is reported, and every list is
// empty but present.
func TestPreviewRuleEventRule(t *testing.T) {
	t.Parallel()

	uc, m := adminUseCase(t)
	ctx := context.Background()
	filter := entity.AlbumPathFilter{Mode: entity.AlbumFilterInclude, Paths: []string{"Media/Crawler"}}

	m.rules.EXPECT().Get(ctx, int64(2)).Return(entity.DeliveryRule{
		ID: 2, TriggerType: entity.TriggerNewFiles, AlbumFilter: filter, Selection: entity.SelectionRating,
	}, nil)
	m.imagesUC.EXPECT().PlanScheduledDraw(ctx, 0, filter, entity.SelectionRating, entity.AlbumSendMode("")).Return(entity.DrawPlan{
		InScope: 2, Pool: pool(2),
	}, nil)

	got, err := uc.PreviewRule(ctx, 2, 5)
	require.NoError(t, err)

	require.Equal(t, 2, got.AlbumsInScope)
	require.Equal(t, 0, got.EligibleAlbums)
	require.Empty(t, got.IntervalError)

	for name, list := range map[string]int{"next_runs": len(got.NextRuns), "recent": len(got.Recent), "candidates": len(got.Candidates)} {
		require.Zero(t, list, name)
	}

	require.NotNil(t, got.NextRuns)
	require.NotNil(t, got.Recent)
	require.NotNil(t, got.Candidates)
}

// Any rule with an interval gets next runs, whatever its trigger — which is
// what lets a schedule-driven trigger added later preview without changes here.
func TestPreviewRuleIntervalOnAnotherTrigger(t *testing.T) {
	t.Parallel()

	uc, m := adminUseCase(t)
	ctx := context.Background()

	m.rules.EXPECT().Get(ctx, int64(9)).Return(entity.DeliveryRule{
		ID: 9, TriggerType: "digest", SendInterval: "@weekly",
	}, nil)
	m.imagesUC.EXPECT().PlanScheduledDraw(ctx, 0, entity.AlbumPathFilter{}, entity.SelectionUniform, entity.AlbumSendMode("")).Return(entity.DrawPlan{InScope: 12}, nil)

	got, err := uc.PreviewRule(ctx, 9, 2)
	require.NoError(t, err)

	require.Equal(t, entity.SelectionUniform, got.Selection, "a stored empty selection reads as uniform")
	require.Len(t, got.NextRuns, 2)
	require.Equal(t, 12, got.AlbumsInScope)
	require.Empty(t, got.Candidates)
}

func TestPreviewRuleBadInterval(t *testing.T) {
	t.Parallel()

	uc, m := adminUseCase(t)
	ctx := context.Background()

	m.rules.EXPECT().Get(ctx, int64(5)).Return(entity.DeliveryRule{
		ID: 5, TriggerType: entity.TriggerScheduled, SendInterval: "sometimes", HistorySize: 1, Selection: entity.SelectionUniform,
	}, nil)
	m.imagesUC.EXPECT().PlanScheduledDraw(ctx, 1, gomock.Any(), entity.SelectionUniform, gomock.Any()).Return(entity.DrawPlan{InScope: 1, Pool: pool(1)}, nil)

	got, err := uc.PreviewRule(ctx, 5, 5)
	require.NoError(t, err)

	require.NotEmpty(t, got.IntervalError)
	require.Empty(t, got.NextRuns)
	require.Len(t, got.Candidates, 1, "the draw is still worth showing")
}

func TestPreviewRuleErrors(t *testing.T) {
	t.Parallel()

	ctx := context.Background()

	uc, m := adminUseCase(t)
	m.rules.EXPECT().Get(ctx, int64(404)).Return(entity.DeliveryRule{}, fmt.Errorf("repo: %w", entity.ErrRuleNotFound))
	_, err := uc.PreviewRule(ctx, 404, 5)
	require.ErrorIs(t, err, entity.ErrRuleNotFound)

	uc, m = adminUseCase(t)
	m.rules.EXPECT().Get(ctx, int64(1)).Return(entity.DeliveryRule{ID: 1, TriggerType: entity.TriggerScheduled, SendInterval: "6h"}, nil)
	m.imagesUC.EXPECT().PlanScheduledDraw(ctx, gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(entity.DrawPlan{}, errBoom)
	_, err = uc.PreviewRule(ctx, 1, 5)
	require.ErrorIs(t, err, errBoom)
}
