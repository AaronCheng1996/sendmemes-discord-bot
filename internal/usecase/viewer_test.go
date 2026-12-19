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

// A sidecar file streams through the media source as the sync reads it: by
// its source file id, under its album's name, with the range passed on.
func TestViewerOpenAlbumFileForwardsRange(t *testing.T) {
	t.Parallel()

	uc, m := viewerUseCase(t)
	files := NewMockAlbumFilesRepo(gomock.NewController(t))
	uc.SetAlbumFiles(files)

	ctx := context.Background()
	m.albums.EXPECT().GetByID(ctx, 4).Return(entity.Album{ID: 4, Name: "Work"}, nil)
	files.EXPECT().Get(ctx, 4, "cg.images.1.0123456789ab.cgz").
		Return(entity.AlbumFile{AlbumID: 4, Source: entity.MediaSourcePCloud, FileID: 44, Name: "cg.images.1.0123456789ab.cgz"}, true, nil)
	m.source.EXPECT().OpenMedia(ctx, entity.Image{
		FileID: 44, URL: "cg.images.1.0123456789ab.cgz", Source: entity.MediaSourcePCloud, AlbumID: 4, AlbumName: "Work",
	}, entity.MediaVariantOriginal, "bytes=100-199").Return(repo.MediaStream{Partial: true}, nil)

	got, err := uc.OpenAlbumFile(ctx, 4, "cg.images.1.0123456789ab.cgz", "bytes=100-199")
	require.NoError(t, err)
	require.True(t, got.Partial)
}

// A file of a missing album, an unknown file, and one no source manages all
// read as not found without reaching the media source.
func TestViewerOpenAlbumFileRefusesWhatItCannotServe(t *testing.T) {
	t.Parallel()

	uc, m := viewerUseCase(t)
	files := NewMockAlbumFilesRepo(gomock.NewController(t))
	ctx := context.Background()

	m.albums.EXPECT().GetByID(ctx, 3).Return(entity.Album{ID: 3}, nil)
	_, err := uc.OpenAlbumFile(ctx, 3, "a.bin", "")
	require.ErrorIs(t, err, entity.ErrViewerNotFound, "no files repo yet")

	uc.SetAlbumFiles(files)

	gone := time.Now()
	m.albums.EXPECT().GetByID(ctx, 1).Return(entity.Album{ID: 1, MissingSince: &gone}, nil)
	m.albums.EXPECT().GetByID(ctx, 2).Return(entity.Album{ID: 2}, nil).Times(2)
	files.EXPECT().Get(ctx, 2, "nope.bin").Return(entity.AlbumFile{}, false, nil)
	files.EXPECT().Get(ctx, 2, "odd.bin").Return(entity.AlbumFile{Source: "manual", Name: "odd.bin"}, true, nil)

	for _, c := range []struct {
		album int
		name  string
	}{{1, "a.bin"}, {2, "nope.bin"}, {2, "odd.bin"}} {
		_, err := uc.OpenAlbumFile(ctx, c.album, c.name, "")
		require.ErrorIs(t, err, entity.ErrViewerNotFound, "%d/%s", c.album, c.name)
	}
}
