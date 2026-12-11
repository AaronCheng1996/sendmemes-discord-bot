package usecase_test

import (
	"context"
	"testing"
	"time"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/repo"
	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/usecase/viewer"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

type viewerMocks struct {
	albums   *MockAlbumsRepo
	images   *MockImagesRepo
	imagesUC *MockImages
	source   *MockMediaSource
}

func viewerUseCase(t *testing.T) (*viewer.UseCase, viewerMocks) {
	t.Helper()

	ctl := gomock.NewController(t)
	m := viewerMocks{
		albums:   NewMockAlbumsRepo(ctl),
		images:   NewMockImagesRepo(ctl),
		imagesUC: NewMockImages(ctl),
		source:   NewMockMediaSource(ctl),
	}
	uc := viewer.New(m.albums, m.images, m.imagesUC, m.source, viewer.NewSigner("k", 0))
	return uc, m
}

// The viewer's sort words map onto the admin list's columns, and each card
// gets the explicit cover or, failing that, the album's first still.
func TestViewerListAlbumsMapsSortAndPicksCovers(t *testing.T) {
	t.Parallel()

	uc, m := viewerUseCase(t)
	ctx := context.Background()

	want := repo.AlbumAdminListQuery{SortBy: "positive_rating", FilterCol: "name", FilterQ: "cat"}
	m.albums.EXPECT().List(ctx, want, 0, 30).Return([]entity.Album{
		{ID: 1, HasCover: true, CoverImageID: 11},
		{ID: 2},
		{ID: 3},
	}, nil)
	m.albums.EXPECT().Count(ctx, want).Return(3, nil)
	m.images.EXPECT().GetFirstByAlbum(ctx, 2).Return(entity.Image{ID: 21}, true, nil)
	m.images.EXPECT().GetFirstByAlbum(ctx, 3).Return(entity.Image{}, false, nil)

	got, total, err := uc.ListAlbums(ctx, entity.ViewerAlbumQuery{Sort: entity.ViewerSortPopular, Search: "cat"}, 0, 30)
	require.NoError(t, err)
	require.Equal(t, 3, total)
	require.Equal(t, []int{11, 21, 0}, []int{got[0].CoverImageID, got[1].CoverImageID, got[2].CoverImageID})
}

func TestViewerListAlbumsDefaultsToRecent(t *testing.T) {
	t.Parallel()

	uc, m := viewerUseCase(t)
	ctx := context.Background()

	want := repo.AlbumAdminListQuery{SortBy: "updated", IDs: []int{4, 5}}
	m.albums.EXPECT().List(ctx, want, 0, 10).Return(nil, nil)
	m.albums.EXPECT().Count(ctx, want).Return(0, nil)

	_, _, err := uc.ListAlbums(ctx, entity.ViewerAlbumQuery{Sort: "bogus", IDs: []int{4, 5}}, 0, 10)
	require.NoError(t, err)
}

// A missing album is not browsable, even by id.
func TestViewerGetAlbumHidesMissing(t *testing.T) {
	t.Parallel()

	uc, m := viewerUseCase(t)
	ctx := context.Background()

	gone := time.Now()
	m.albums.EXPECT().GetByID(ctx, 7).Return(entity.Album{ID: 7, MissingSince: &gone}, nil)

	_, _, err := uc.GetAlbum(ctx, 7)
	require.ErrorIs(t, err, entity.ErrViewerNotFound)
}

func TestViewerGetAlbumReturnsReadingOrder(t *testing.T) {
	t.Parallel()

	uc, m := viewerUseCase(t)
	ctx := context.Background()

	album := entity.Album{ID: 7, HasCover: true, CoverImageID: 70}
	pages := []entity.Image{{ID: 70, IsCover: true}, {ID: 71}, {ID: 72, Kind: entity.MediaKindVideo}}
	m.albums.EXPECT().GetByID(ctx, 7).Return(album, nil)
	m.imagesUC.EXPECT().GetComicPages(ctx, album).Return(pages, nil)

	got, media, err := uc.GetAlbum(ctx, 7)
	require.NoError(t, err)
	require.Equal(t, pages, media)
	require.Equal(t, 3, got.Album.MediaCount)
	require.Equal(t, 70, got.CoverImageID)
}

// Only live, source-backed files are streamed: a soft-deleted row and a
// manually created literal-URL row both read as not found, without ever
// reaching the media source.
func TestViewerOpenMediaRefusesWhatItCannotServe(t *testing.T) {
	t.Parallel()

	uc, m := viewerUseCase(t)
	ctx := context.Background()

	gone := time.Now()
	m.images.EXPECT().GetByID(ctx, 1).Return(entity.Image{ID: 1, Source: entity.MediaSourcePCloud, DeletedAt: &gone}, nil)
	m.images.EXPECT().GetByID(ctx, 2).Return(entity.Image{ID: 2, Source: "manual", URL: "https://x.test/a.png"}, nil)

	_, err := uc.OpenMedia(ctx, 1, entity.MediaVariantOriginal, "")
	require.ErrorIs(t, err, entity.ErrViewerNotFound)
	_, err = uc.OpenMedia(ctx, 2, entity.MediaVariantOriginal, "")
	require.ErrorIs(t, err, entity.ErrViewerNotFound)
}

func TestViewerOpenMediaForwardsRange(t *testing.T) {
	t.Parallel()

	uc, m := viewerUseCase(t)
	ctx := context.Background()

	img := entity.Image{ID: 3, Source: entity.MediaSourcePCloud, FileID: 33}
	m.images.EXPECT().GetByID(ctx, 3).Return(img, nil)
	m.source.EXPECT().OpenMedia(ctx, img, entity.MediaVariantOriginal, "bytes=0-1").
		Return(repo.MediaStream{Partial: true}, nil)

	got, err := uc.OpenMedia(ctx, 3, entity.MediaVariantOriginal, "bytes=0-1")
	require.NoError(t, err)
	require.True(t, got.Partial)
}

func TestViewerFeedClampsLimit(t *testing.T) {
	t.Parallel()

	uc, m := viewerUseCase(t)
	ctx := context.Background()

	m.images.EXPECT().ListRandom(ctx, 50).Return(nil, nil)
	m.images.EXPECT().ListRandom(ctx, 1).Return(nil, nil)

	_, err := uc.Feed(ctx, 10_000)
	require.NoError(t, err)
	_, err = uc.Feed(ctx, 0)
	require.NoError(t, err)
}
