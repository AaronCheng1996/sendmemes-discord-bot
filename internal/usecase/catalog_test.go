package usecase_test

import (
	"context"
	"errors"
	"testing"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
	adminuc "github.com/AaronCheng1996/sendmemes-discord-bot/internal/usecase/admin"
	cataloguc "github.com/AaronCheng1996/sendmemes-discord-bot/internal/usecase/catalog"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

// A post the catalog could never find again is refused, not stored.
func TestCatalogRememberValidates(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	repo := NewMockCatalogPostsRepo(gomock.NewController(t))
	uc := cataloguc.New(repo)

	for _, bad := range []*entity.CatalogPost{
		{AlbumID: 1, ThreadID: "t"},
		{ChannelID: "f", ThreadID: "t"},
		{ChannelID: "f", AlbumID: 1, ThreadID: "  "},
	} {
		require.ErrorIs(t, uc.Remember(ctx, bad), cataloguc.ErrInvalidPost, "%+v", bad)
	}

	repo.EXPECT().Save(ctx, &entity.CatalogPost{ChannelID: "f", AlbumID: 1, ThreadID: "t", RuleID: 2}).Return(nil)
	require.NoError(t, uc.Remember(ctx, &entity.CatalogPost{ChannelID: " f ", AlbumID: 1, ThreadID: "t ", RuleID: 2}))

	found, ok, err := uc.PostByThread(ctx, " ")
	require.NoError(t, err)
	require.False(t, ok, "a blank thread id asks the repo nothing")
	require.Zero(t, found)
}

// errBackfillFailed stands for the error a backfill that posted nothing returns.
var errBackfillFailed = errors.New("no album could be posted")

type catalogAdminMocks struct {
	rules    *MockRules
	imagesUC *MockImages
	audit    *MockAdminAuditRepo
	runtime  *MockAdminRuntime
	jobs     *MockJobs
	catalog  *MockCatalog
}

func catalogAdmin(t *testing.T) (*adminuc.UseCase, catalogAdminMocks) {
	t.Helper()

	ctrl := gomock.NewController(t)
	m := catalogAdminMocks{
		rules:    NewMockRules(ctrl),
		imagesUC: NewMockImages(ctrl),
		audit:    NewMockAdminAuditRepo(ctrl),
		runtime:  NewMockAdminRuntime(ctrl),
		jobs:     NewMockJobs(ctrl),
		catalog:  NewMockCatalog(ctrl),
	}

	uc := adminuc.New(
		NewMockAlbumsRepo(ctrl), NewMockImagesRepo(ctrl), m.imagesUC, m.rules,
		NewMockAppSettings(ctrl), m.audit, NewMockSyncEventsRepo(ctrl), NewMockTaskRuns(ctrl),
		NewMockSystemRepo(ctrl), NewMockStatsRepo(ctrl), m.runtime, m.jobs, entity.AlbumSendModeRandom,
		adminuc.WithCatalog(m.catalog),
	)

	return uc, m
}

// A catalog rule's preview says how many albums a backfill would post.
func TestPreviewRuleCatalogCountsUnposted(t *testing.T) {
	t.Parallel()

	uc, m := catalogAdmin(t)
	ctx := context.Background()
	filter := entity.AlbumPathFilter{Mode: entity.AlbumFilterInclude, Paths: []string{"Memes"}}

	m.rules.EXPECT().Get(ctx, int64(4)).Return(entity.DeliveryRule{
		ID: 4, TriggerType: entity.TriggerCatalog, ChannelID: "forum", AlbumFilter: filter, Selection: entity.SelectionUniform,
	}, nil)
	m.imagesUC.EXPECT().PlanScheduledDraw(ctx, 0, filter, entity.SelectionUniform, entity.AlbumSendMode("")).
		Return(entity.DrawPlan{InScope: 5}, nil)
	m.catalog.EXPECT().Unposted(ctx, "forum", filter).Return([]entity.Album{{ID: 1}, {ID: 3}}, nil)

	got, err := uc.PreviewRule(ctx, 4, 5)
	require.NoError(t, err)
	require.Equal(t, 5, got.AlbumsInScope)
	require.Equal(t, 2, got.CatalogUnposted)
	require.Empty(t, got.NextRuns)
}

// Only a catalog rule can be backfilled, and saying so is an immediate error
// rather than a job that fails a moment later.
func TestBackfillCatalogRejectsOtherTriggers(t *testing.T) {
	t.Parallel()

	uc, m := catalogAdmin(t)
	ctx := context.Background()

	m.rules.EXPECT().Get(ctx, int64(1)).Return(entity.DeliveryRule{ID: 1, TriggerType: entity.TriggerScheduled}, nil)

	_, err := uc.BackfillCatalog(ctx, 1, "tester")
	require.ErrorIs(t, err, entity.ErrNotCatalogRule)

	m.rules.EXPECT().Get(ctx, int64(9)).Return(entity.DeliveryRule{}, entity.ErrRuleNotFound)

	_, err = uc.BackfillCatalog(ctx, 9, "tester")
	require.ErrorIs(t, err, entity.ErrRuleNotFound)
}

// The backfill runs as a job: its counts become the job's result and the
// audit trail's metadata, and a pass that posted nothing fails the job.
func TestBackfillCatalogRunsAsJob(t *testing.T) {
	t.Parallel()

	uc, m := catalogAdmin(t)
	ctx := context.Background()

	m.rules.EXPECT().Get(ctx, int64(4)).Return(entity.DeliveryRule{ID: 4, Name: "Catalog", TriggerType: entity.TriggerCatalog}, nil).Times(2)

	var run func(context.Context) (map[string]any, error)

	m.jobs.EXPECT().Start(entity.JobKindCatalogBackfill, "Catalog", gomock.Any()).
		DoAndReturn(func(_ entity.JobKind, label string, fn func(context.Context) (map[string]any, error)) entity.Job {
			run = fn

			return entity.Job{ID: "1", Kind: entity.JobKindCatalogBackfill, Label: label}
		}).Times(2)
	m.audit.EXPECT().Insert(gomock.Any(), gomock.Any()).Return(nil).Times(2)

	job, err := uc.BackfillCatalog(ctx, 4, "tester")
	require.NoError(t, err)
	require.Equal(t, entity.JobKindCatalogBackfill, job.Kind)

	m.runtime.EXPECT().BackfillCatalog(gomock.Any(), int64(4)).Return(entity.CatalogBackfillResult{Pending: 3, Posted: 2, Failed: 1}, nil)

	result, err := run(ctx)
	require.NoError(t, err)
	require.Equal(t, map[string]any{"pending": 3, "posted": 2, "failed": 1}, result)

	_, err = uc.BackfillCatalog(ctx, 4, "tester")
	require.NoError(t, err)

	m.runtime.EXPECT().BackfillCatalog(gomock.Any(), int64(4)).
		Return(entity.CatalogBackfillResult{Pending: 3, Failed: 3, Stopped: "3 posts failed in a row"}, errBackfillFailed)

	_, err = run(ctx)
	require.ErrorIs(t, err, errBackfillFailed)
}
