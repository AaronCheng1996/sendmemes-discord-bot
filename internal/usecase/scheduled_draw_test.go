package usecase_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/usecase/images"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

var errBoom = errors.New("boom")

func drawUseCase(t *testing.T) (*images.UseCase, *MockAlbumsRepo) {
	t.Helper()

	ctrl := gomock.NewController(t)
	albums := NewMockAlbumsRepo(ctrl)

	return images.New(NewMockImagesRepo(ctrl), albums, NewMockMediaSource(ctrl), ""), albums
}

func crawlerOnly() entity.AlbumPathFilter {
	return entity.AlbumPathFilter{Mode: entity.AlbumFilterInclude, Paths: []string{"Media/Crawler"}}
}

// The draw reads the rule's scope and the history window, and only ever picks
// an album outside that window.
func TestGetScheduledAlbumSkipsTheHistoryWindow(t *testing.T) {
	t.Parallel()

	uc, albums := drawUseCase(t)
	ctx := context.Background()

	albums.EXPECT().ListDrawCandidates(ctx, crawlerOnly()).Return([]entity.DrawCandidate{
		{AlbumID: 1, PositiveRating: 50}, {AlbumID: 2}, {AlbumID: 3, PositiveRating: 9},
	}, nil)
	albums.EXPECT().ListRecentlySent(ctx, 2).Return([]entity.RecentSend{
		{AlbumID: 1, LastSentAt: time.Now()}, {AlbumID: 3, LastSentAt: time.Now()},
	}, nil)
	albums.EXPECT().GetByID(ctx, 2).Return(entity.Album{ID: 2, Name: "the only eligible one"}, nil)

	got, err := uc.GetScheduledAlbum(ctx, 2, crawlerOnly(), entity.SelectionRating, "")
	require.NoError(t, err)
	require.Equal(t, 2, got.ID)
}

// When every album in scope is inside the window the window resets, still
// within the rule's scope.
func TestGetScheduledAlbumFallsBackToTheWholeScope(t *testing.T) {
	t.Parallel()

	uc, albums := drawUseCase(t)
	ctx := context.Background()

	albums.EXPECT().ListDrawCandidates(ctx, crawlerOnly()).Return([]entity.DrawCandidate{{AlbumID: 7}}, nil)
	albums.EXPECT().ListRecentlySent(ctx, 10).Return([]entity.RecentSend{{AlbumID: 7}}, nil)
	albums.EXPECT().GetByID(ctx, 7).Return(entity.Album{ID: 7}, nil)

	got, err := uc.GetScheduledAlbum(ctx, 10, crawlerOnly(), entity.SelectionUniform, "")
	require.NoError(t, err)
	require.Equal(t, 7, got.ID)
}

// Nothing in scope is an error, not a pick from outside the rule's scope.
func TestGetScheduledAlbumEmptyScope(t *testing.T) {
	t.Parallel()

	uc, albums := drawUseCase(t)
	ctx := context.Background()

	albums.EXPECT().ListDrawCandidates(ctx, crawlerOnly()).Return([]entity.DrawCandidate{}, nil)
	albums.EXPECT().ListRecentlySent(ctx, 10).Return([]entity.RecentSend{}, nil)

	_, err := uc.GetScheduledAlbum(ctx, 10, crawlerOnly(), entity.SelectionUniform, "")
	require.ErrorIs(t, err, entity.ErrNoAlbumsInScope)
}

func TestGetScheduledAlbumRepoErrors(t *testing.T) {
	t.Parallel()

	ctx := context.Background()

	uc, albums := drawUseCase(t)
	albums.EXPECT().ListDrawCandidates(ctx, gomock.Any()).Return(nil, errBoom)
	_, err := uc.GetScheduledAlbum(ctx, 10, entity.AlbumPathFilter{}, entity.SelectionUniform, "")
	require.ErrorIs(t, err, errBoom)

	uc, albums = drawUseCase(t)
	albums.EXPECT().ListDrawCandidates(ctx, gomock.Any()).Return([]entity.DrawCandidate{{AlbumID: 1}}, nil)
	albums.EXPECT().ListRecentlySent(ctx, 10).Return(nil, errBoom)
	_, err = uc.GetScheduledAlbum(ctx, 10, entity.AlbumPathFilter{}, entity.SelectionUniform, "")
	require.ErrorIs(t, err, errBoom)
}

// The plan is what the rule preview shows: the window, the counts, and the
// pool with each album's odds under the rule's selection.
func TestPlanScheduledDraw(t *testing.T) {
	t.Parallel()

	uc, albums := drawUseCase(t)
	ctx := context.Background()

	sent := time.Date(2026, 12, 11, 9, 0, 0, 0, time.UTC)
	recent := []entity.RecentSend{{AlbumID: 1, AlbumName: "a", LastSentAt: sent}}
	albums.EXPECT().ListDrawCandidates(ctx, entity.AlbumPathFilter{}).Return([]entity.DrawCandidate{
		{AlbumID: 1, AlbumName: "a", PositiveRating: 9},
		{AlbumID: 2, AlbumName: "b", PositiveRating: 2, MediaCount: 40},
		{AlbumID: 3, AlbumName: "c", MediaCount: 5},
	}, nil)
	albums.EXPECT().ListRecentlySent(ctx, 1).Return(recent, nil)

	plan, err := uc.PlanScheduledDraw(ctx, 1, entity.AlbumPathFilter{}, entity.SelectionRating, "")
	require.NoError(t, err)

	require.Equal(t, 3, plan.InScope)
	require.Equal(t, 2, plan.Eligible())
	require.Equal(t, recent, plan.Recent)
	require.Equal(t, []entity.DrawCandidate{
		{AlbumID: 2, AlbumName: "b", PositiveRating: 2, MediaCount: 40, Probability: 0.75},
		{AlbumID: 3, AlbumName: "c", MediaCount: 5, Probability: 0.25},
	}, plan.Pool)
}

// A rule set to Video draws only from albums that hold a video: anything else
// would be picked and then post nothing. The scope it reports shrinks with it,
// and the history window still applies inside it.
func TestScheduledDrawInVideoModeSkipsAlbumsWithoutVideos(t *testing.T) {
	t.Parallel()

	uc, albums := drawUseCase(t)
	ctx := context.Background()

	albums.EXPECT().ListDrawCandidates(ctx, entity.AlbumPathFilter{}).Return([]entity.DrawCandidate{
		{AlbumID: 1, MediaCount: 30},
		{AlbumID: 2, MediaCount: 12, VideoCount: 3},
		{AlbumID: 3, MediaCount: 4, VideoCount: 1},
	}, nil).Times(2)
	albums.EXPECT().ListRecentlySent(ctx, 1).Return([]entity.RecentSend{{AlbumID: 3}}, nil).Times(2)
	albums.EXPECT().GetByID(ctx, 2).Return(entity.Album{ID: 2}, nil)

	plan, err := uc.PlanScheduledDraw(ctx, 1, entity.AlbumPathFilter{}, entity.SelectionUniform, entity.AlbumSendModeVideo)
	require.NoError(t, err)
	require.Equal(t, 2, plan.InScope)
	require.Equal(t, 1, plan.Eligible())

	got, err := uc.GetScheduledAlbum(ctx, 1, entity.AlbumPathFilter{}, entity.SelectionUniform, entity.AlbumSendModeVideo)
	require.NoError(t, err)
	require.Equal(t, 2, got.ID)
}

// No album with a video in scope is the same error as an empty scope.
func TestScheduledDrawInVideoModeWithNoVideos(t *testing.T) {
	t.Parallel()

	uc, albums := drawUseCase(t)
	ctx := context.Background()

	albums.EXPECT().ListDrawCandidates(ctx, gomock.Any()).Return([]entity.DrawCandidate{{AlbumID: 1, MediaCount: 9}}, nil)
	albums.EXPECT().ListRecentlySent(ctx, 5).Return(nil, nil)

	_, err := uc.GetScheduledAlbum(ctx, 5, entity.AlbumPathFilter{}, entity.SelectionUniform, entity.AlbumSendModeVideo)
	require.ErrorIs(t, err, entity.ErrNoAlbumsInScope)
}
