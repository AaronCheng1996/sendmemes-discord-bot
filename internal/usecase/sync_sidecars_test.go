package usecase_test

import (
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/repo"
	syncuc "github.com/AaronCheng1996/sendmemes-discord-bot/internal/usecase/sync"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

// sidecarSync is a sync use case that keeps sidecar files and follows
// options, with every mock it talks to.
type sidecarSync struct {
	uc        *syncuc.UseCase
	source    *MockMediaSource
	albums    *MockAlbumsRepo
	images    *MockImagesRepo
	events    *MockSyncEventsRepo
	files     *MockAlbumFilesRepo
	publisher *MockEventPublisher
}

func newSidecarSync(t *testing.T, opts entity.AppOptions) *sidecarSync {
	t.Helper()

	ctl := gomock.NewController(t)
	s := &sidecarSync{
		source:    NewMockMediaSource(ctl),
		albums:    NewMockAlbumsRepo(ctl),
		images:    NewMockImagesRepo(ctl),
		events:    NewMockSyncEventsRepo(ctl),
		files:     NewMockAlbumFilesRepo(ctl),
		publisher: NewMockEventPublisher(ctl),
	}

	settings := NewMockAppSettings(ctl)
	settings.EXPECT().Get(gomock.Any()).Return(entity.AppSettings{Options: opts}, nil).AnyTimes()

	s.uc = syncuc.New(s.source, testSourceName, s.albums, s.images, s.events, testDefaultSendMode)
	s.uc.SetAlbumFiles(s.files)
	s.uc.SetSettings(settings)
	s.uc.SetPublisher(s.publisher)

	return s
}

// Every file below a merge path lands in that folder's album, named after
// its subfolder so the album reads chapter by chapter. The merge folder's own
// id is used to resolve the album even when a subfolder's file comes first.
func TestSyncImagesMergePaths(t *testing.T) {
	t.Parallel()

	s := newSidecarSync(t, entity.AppOptions{AlbumMergePaths: []string{"media/comic"}})
	ctx := context.Background()
	comic := entity.Album{ID: 1, Name: "Comic", SourcePath: "Media/Comic"}

	s.albums.EXPECT().Count(ctx, countQuery()).Return(1, nil)
	s.source.EXPECT().ListMedia(ctx).Return([]repo.MediaEntry{
		{FileID: 2, Name: "001.jpg", ParentFolderName: "Ch1", ParentFolderID: 501, ParentPath: "Media/Comic/Ch1", Kind: entity.MediaKindImage},
		{FileID: 1, Name: "cover.jpg", ParentFolderName: "Comic", ParentFolderID: 500, ParentPath: "Media/Comic", Kind: entity.MediaKindImage},
		{FileID: 3, Name: "001.jpg", ParentFolderName: "Ch2", ParentFolderID: 502, ParentPath: "Media/Comic/Ch2", Kind: entity.MediaKindImage},
		{FileID: 4, Name: "1.jpg", ParentFolderName: "Other", ParentFolderID: 600, ParentPath: "Media/Other", Kind: entity.MediaKindImage},
	}, nil)

	s.albums.EXPECT().ResolveByFolder(ctx, repo.DiscoveredFolder{ID: 500, Name: "Comic", Path: "Media/Comic"}, testDefaultSendMode).
		Return(comic, repo.AlbumResolution{}, nil)
	other := entity.Album{ID: 2, Name: "Other"}
	s.albums.EXPECT().ResolveByFolder(ctx, repo.DiscoveredFolder{ID: 600, Name: "Other", Path: "Media/Other"}, testDefaultSendMode).
		Return(other, repo.AlbumResolution{}, nil)

	for id, name := range map[int64]string{2: "Ch1 - 001.jpg", 1: "cover.jpg", 3: "Ch2 - 001.jpg"} {
		s.images.EXPECT().UpsertByFileID(ctx, entity.Image{FileID: id, URL: name, Source: testSourceName, AlbumID: 1, Kind: entity.MediaKindImage}).
			Return(false, nil)
	}
	s.images.EXPECT().UpsertByFileID(ctx, entity.Image{FileID: 4, URL: "1.jpg", Source: testSourceName, AlbumID: 2, Kind: entity.MediaKindImage}).
		Return(false, nil)

	noCoverCleanup(ctx, s.albums, s.images, comic, []int64{2, 1, 3})
	noCoverCleanup(ctx, s.albums, s.images, other, []int64{4})
	s.files.EXPECT().SoftDeleteNotIn(ctx, gomock.Any(), testSourceName, []int64{}).Return(nil, nil).Times(2)

	// The chapters' own albums are not seen, so they will be flagged missing.
	s.albums.EXPECT().ClearMissing(ctx, []string{"Comic", "Other"}).Return(nil)
	s.albums.EXPECT().MarkMissingExcept(ctx, []string{"Comic", "Other"}).Return(nil, nil)

	report, err := s.uc.SyncImages(ctx)
	require.NoError(t, err)
	require.Empty(t, report.Events)
}

// Only the files sidecar_files names are kept. A new album.json is read and
// applied; a file too large is listed without being read; a file that went
// away is retired. Viewers hear about all three through album.updated.
func TestSyncImagesSidecarFiles(t *testing.T) {
	t.Parallel()

	patterns := []string{"album.json", "*.txt"}
	s := newSidecarSync(t, entity.AppOptions{SidecarFiles: &patterns})
	ctx := context.Background()
	album := entity.Album{
		ID: 1, Name: "Comic", SendMode: entity.AlbumSendModeOrder, SendConfigJSON: "{}",
		Attributes: json.RawMessage(`{"keep":1}`),
	}

	s.albums.EXPECT().Count(ctx, countQuery()).Return(1, nil)
	s.source.EXPECT().ListMedia(ctx).Return([]repo.MediaEntry{
		{FileID: 1, Name: "1.jpg", ParentFolderName: "Comic", ParentPath: "Media/Comic", Kind: entity.MediaKindImage},
		{FileID: 2, Name: "album.json", ParentFolderName: "Comic", ParentPath: "Media/Comic", Kind: entity.MediaKindFile, Size: 60, Version: "v1"},
		{FileID: 3, Name: "big.txt", ParentFolderName: "Comic", ParentPath: "Media/Comic", Kind: entity.MediaKindFile, Size: 1 << 20, Version: "v1"},
		{FileID: 4, Name: "thumbs.db", ParentFolderName: "Comic", ParentPath: "Media/Comic", Kind: entity.MediaKindFile, Size: 10},
	}, nil)

	s.albums.EXPECT().ResolveByFolder(ctx, gomock.Any(), testDefaultSendMode).Return(album, repo.AlbumResolution{}, nil)
	s.images.EXPECT().UpsertByFileID(ctx, gomock.Any()).Return(false, nil)
	noCoverCleanup(ctx, s.albums, s.images, album, []int64{1})

	// album.json: new, so it is read (a BOM is dropped) and applied.
	manifest := `{"display":"reader","attributes":{"spread":{"rtl":true}},"pages":[1,2]}`
	s.files.EXPECT().Find(ctx, testSourceName, int64(2)).Return(entity.AlbumFile{}, false, nil)
	s.source.EXPECT().OpenMedia(ctx, entity.Image{FileID: 2, URL: "album.json", Source: testSourceName, AlbumName: "Comic"}, entity.MediaVariantOriginal, "").
		Return(repo.MediaStream{Body: io.NopCloser(strings.NewReader("\uFEFF" + manifest))}, nil)
	s.files.EXPECT().Upsert(ctx, entity.AlbumFile{
		AlbumID: 1, Source: testSourceName, FileID: 2, Name: "album.json", Size: 60, Version: "v1", Content: &manifest,
	}).Return(nil)

	reader := entity.AlbumDisplayReader
	s.albums.EXPECT().Update(ctx, 1, entity.AlbumEdit{
		Name: "Comic", SendMode: entity.AlbumSendModeOrder, SendConfigJSON: "{}",
		Display: &reader, Attributes: json.RawMessage(`{"keep":1,"spread":{"rtl":true}}`),
	}).Return(album, nil)

	// big.txt: listed, never read.
	s.files.EXPECT().Find(ctx, testSourceName, int64(3)).Return(entity.AlbumFile{}, false, nil)
	s.files.EXPECT().Upsert(ctx, gomock.Any()).DoAndReturn(func(_ context.Context, f entity.AlbumFile) error {
		require.Equal(t, "big.txt", f.Name)
		require.Nil(t, f.Content)
		require.NotEmpty(t, f.Error)

		return nil
	})

	s.files.EXPECT().SoftDeleteNotIn(ctx, 1, testSourceName, []int64{2, 3}).Return([]string{"old.txt"}, nil)
	expectNothingMissing(s.albums)

	s.publisher.EXPECT().Publish(ctx, entity.EventAlbumUpdated, entity.AlbumEventData{
		AlbumID: 1, AlbumName: "Comic", FileNames: []string{"album.json", "big.txt", "old.txt"},
	})
	s.publisher.EXPECT().Publish(ctx, entity.EventSyncFinished, gomock.Any())

	_, err := s.uc.SyncImages(ctx)
	require.NoError(t, err)
}

// A sidecar file the source reports unchanged is not read again, and a sync
// that changed nothing publishes nothing.
func TestSyncImagesUnchangedSidecarIsNotRead(t *testing.T) {
	t.Parallel()

	s := newSidecarSync(t, entity.AppOptions{})
	ctx := context.Background()
	album := entity.Album{ID: 1, Name: "Comic"}
	text := `{"display":"grid"}`

	s.albums.EXPECT().Count(ctx, countQuery()).Return(1, nil)
	s.source.EXPECT().ListMedia(ctx).Return([]repo.MediaEntry{
		{FileID: 1, Name: "1.jpg", ParentFolderName: "Comic", Kind: entity.MediaKindImage},
		{FileID: 2, Name: "Album.JSON", ParentFolderName: "Comic", Kind: entity.MediaKindFile, Size: 18, Version: "v1"},
	}, nil)

	s.albums.EXPECT().ResolveByFolder(ctx, gomock.Any(), testDefaultSendMode).Return(album, repo.AlbumResolution{}, nil)
	s.images.EXPECT().UpsertByFileID(ctx, gomock.Any()).Return(false, nil)
	noCoverCleanup(ctx, s.albums, s.images, album, []int64{1})

	s.files.EXPECT().Find(ctx, testSourceName, int64(2)).Return(entity.AlbumFile{
		AlbumID: 1, FileID: 2, Name: "Album.JSON", Size: 18, Version: "v1", Content: &text,
	}, true, nil)
	s.files.EXPECT().SoftDeleteNotIn(ctx, 1, testSourceName, []int64{2}).Return(nil, nil)
	expectNothingMissing(s.albums)

	_, err := s.uc.SyncImages(ctx)
	require.NoError(t, err)
}

// An album.json that cannot be applied leaves the album alone and says why
// on the file's row.
func TestSyncImagesInvalidManifestIsRecorded(t *testing.T) {
	t.Parallel()

	s := newSidecarSync(t, entity.AppOptions{})
	ctx := context.Background()
	album := entity.Album{ID: 1, Name: "Comic"}

	s.albums.EXPECT().Count(ctx, countQuery()).Return(1, nil)
	s.source.EXPECT().ListMedia(ctx).Return([]repo.MediaEntry{
		{FileID: 1, Name: "1.jpg", ParentFolderName: "Comic", Kind: entity.MediaKindImage},
		{FileID: 2, Name: "album.json", ParentFolderName: "Comic", Kind: entity.MediaKindFile, Size: 20, Version: "v2"},
	}, nil)

	s.albums.EXPECT().ResolveByFolder(ctx, gomock.Any(), testDefaultSendMode).Return(album, repo.AlbumResolution{}, nil)
	s.images.EXPECT().UpsertByFileID(ctx, gomock.Any()).Return(false, nil)
	noCoverCleanup(ctx, s.albums, s.images, album, []int64{1})

	s.files.EXPECT().Find(ctx, testSourceName, int64(2)).Return(entity.AlbumFile{}, false, nil)
	s.source.EXPECT().OpenMedia(ctx, gomock.Any(), entity.MediaVariantOriginal, "").
		Return(repo.MediaStream{Body: io.NopCloser(strings.NewReader(`{"display":"not a display!"}`))}, nil)

	var saved []entity.AlbumFile
	s.files.EXPECT().Upsert(ctx, gomock.Any()).DoAndReturn(func(_ context.Context, f entity.AlbumFile) error {
		saved = append(saved, f)
		return nil
	}).Times(2)
	s.files.EXPECT().SoftDeleteNotIn(ctx, 1, testSourceName, []int64{2}).Return(nil, nil)
	expectNothingMissing(s.albums)

	s.publisher.EXPECT().Publish(ctx, entity.EventAlbumUpdated, gomock.Any())
	s.publisher.EXPECT().Publish(ctx, entity.EventSyncFinished, gomock.Any())

	_, err := s.uc.SyncImages(ctx)
	require.NoError(t, err)
	require.Len(t, saved, 2)
	require.Empty(t, saved[0].Error)
	require.Contains(t, saved[1].Error, "album.json")
	require.NotNil(t, saved[1].Content)
}
