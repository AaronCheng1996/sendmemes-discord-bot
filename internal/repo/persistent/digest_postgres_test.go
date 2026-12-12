package persistent_test

import (
	"context"
	"testing"
	"time"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/repo"
	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/repo/persistent"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/require"
)

// The digest period every test below reads: one week, half-open.
var (
	digestSince = time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC) //nolint:gochecknoglobals // test fixture
	digestUntil = digestSince.Add(7 * 24 * time.Hour)          //nolint:gochecknoglobals // test fixture
)

// seedDigestLibrary builds a small library around the period:
//
//	Old      Media/Old       before  rating 5, posted in the period; 3 old files,
//	                                 +2 images +1 video in the period, one of
//	                                 them deleted again, one file after it
//	Fresh    Media/Fresh     during  4 images, 1 video
//	Crawled  Crawler/Artist  during  rating 2, 1 image
//	Gone     Media/Gone      during  rating 9 but missing: counts nowhere
//	Quiet    Media/Quiet     before  rating 1, 2 old images, posted before
//	Later    Media/Later     after   1 image after the period
func seedDigestLibrary(t *testing.T, conn *pgx.Conn) {
	t.Helper()

	before := digestSince.Add(-30 * 24 * time.Hour)
	during := digestSince.Add(24 * time.Hour)
	after := digestUntil.Add(time.Hour)

	album := func(id int, name, path string, created time.Time, rating int, lastSent, missing *time.Time) {
		mustExec(t, conn, `INSERT INTO albums (id, name, source_path, created_at, positive_rating, last_sent_at, missing_since)
			VALUES ($1, $2, $3, $4, $5, $6, $7)`, id, name, path, created, rating, lastSent, missing)
	}
	fileID := int64(0)
	file := func(albumID int, kind string, created time.Time, deleted *time.Time) {
		fileID++
		mustExec(t, conn, `INSERT INTO images (url, source, album_id, file_id, kind, created_at, deleted_at)
			VALUES ($1, 'local', $2, $3, $4, $5, $6)`, "f.jpg", albumID, fileID, kind, created, deleted)
	}

	sent := digestSince.Add(48 * time.Hour)
	sentBefore := before.Add(time.Hour)
	album(1, "Old", "Media/Old", before, 5, &sent, nil)
	album(2, "Fresh", "Media/Fresh", during, 0, nil, nil)
	album(3, "Crawled", "Crawler/Artist", during.Add(time.Hour), 2, nil, nil)
	album(4, "Gone", "Media/Gone", during, 9, nil, &after)
	album(5, "Quiet", "Media/Quiet", before, 1, &sentBefore, nil)
	album(6, "Later", "Media/Later", after, 0, nil, nil)

	for range 3 {
		file(1, entity.MediaKindImage, before, nil)
	}

	file(1, entity.MediaKindImage, during, nil)
	file(1, entity.MediaKindImage, during, nil)
	file(1, entity.MediaKindVideo, during, nil)
	file(1, entity.MediaKindImage, during, &during) // arrived and was retired again
	file(1, entity.MediaKindImage, after, nil)      // outside the half-open period

	for range 4 {
		file(2, entity.MediaKindImage, during, nil)
	}

	file(2, entity.MediaKindVideo, during, nil)
	file(3, entity.MediaKindImage, during, nil)
	file(4, entity.MediaKindImage, during, nil)
	file(4, entity.MediaKindImage, during, nil)
	file(5, entity.MediaKindImage, before, nil)
	file(5, entity.MediaKindImage, before, nil)
	file(6, entity.MediaKindImage, after, nil)
}

func TestDigestRepoSummarize(t *testing.T) {
	t.Parallel()

	pg, conn := newTestDB(t)
	seedDigestLibrary(t, conn)

	r := persistent.NewDigestRepo(pg)

	got, err := r.Summarize(context.Background(), &repo.DigestQuery{Since: digestSince, Until: digestUntil})
	require.NoError(t, err)

	require.Equal(t, []entity.DigestAlbum{
		{ID: 2, Name: "Fresh", Rating: 0, Images: 4, Videos: 1},
		{ID: 3, Name: "Crawled", Rating: 2, Images: 1},
	}, got.NewAlbums, "created in the period, oldest first; the missing album is left out")
	require.Equal(t, 2, got.NewAlbumCount)

	require.Equal(t, []entity.DigestAlbum{{ID: 1, Name: "Old", Rating: 5, Images: 2, Videos: 1}}, got.UpdatedAlbums,
		"only live files from inside the period count")
	require.Equal(t, 1, got.UpdatedAlbumCount)

	require.Equal(t, 7, got.NewImages)
	require.Equal(t, 2, got.NewVideos)
	require.Equal(t, 1, got.SentAlbums)

	require.Equal(t, []entity.DigestAlbum{
		{ID: 1, Name: "Old", Rating: 5, Images: 6, Videos: 1},
		{ID: 3, Name: "Crawled", Rating: 2, Images: 1},
		{ID: 5, Name: "Quiet", Rating: 1, Images: 2},
	}, got.TopAlbums, "rated albums only, best first, with what they hold now")

	require.Equal(t, 5, got.LibraryAlbums)
	require.Equal(t, 14, got.LibraryImages)
	require.Equal(t, 2, got.LibraryVideos)
}

func TestDigestRepoHonorsTheAlbumFilter(t *testing.T) {
	t.Parallel()

	pg, conn := newTestDB(t)
	seedDigestLibrary(t, conn)

	r := persistent.NewDigestRepo(pg)

	got, err := r.Summarize(context.Background(), &repo.DigestQuery{
		Since:  digestSince,
		Until:  digestUntil,
		Filter: entity.AlbumPathFilter{Mode: entity.AlbumFilterExclude, Paths: []string{"crawler"}},
	})
	require.NoError(t, err)

	require.Equal(t, 1, got.NewAlbumCount)
	require.Equal(t, "Fresh", got.NewAlbums[0].Name)
	require.Equal(t, 6, got.NewImages)
	require.Len(t, got.TopAlbums, 2)
	require.Equal(t, 4, got.LibraryAlbums)

	only, err := r.Summarize(context.Background(), &repo.DigestQuery{
		Since:  digestSince,
		Until:  digestUntil,
		Filter: entity.AlbumPathFilter{Mode: entity.AlbumFilterInclude, Paths: []string{"Crawler"}},
	})
	require.NoError(t, err)

	require.Equal(t, 1, only.NewAlbumCount)
	require.Equal(t, "Crawled", only.NewAlbums[0].Name)
	require.Equal(t, 0, only.UpdatedAlbumCount)
	require.Empty(t, only.UpdatedAlbums)
	require.Equal(t, 1, only.LibraryAlbums)
}

func TestDigestRepoCapsListsButCountsEverything(t *testing.T) {
	t.Parallel()

	pg, conn := newTestDB(t)
	seedDigestLibrary(t, conn)

	r := persistent.NewDigestRepo(pg)

	got, err := r.Summarize(context.Background(), &repo.DigestQuery{
		Since: digestSince, Until: digestUntil, ListLimit: 1, TopLimit: 1,
	})
	require.NoError(t, err)

	require.Len(t, got.NewAlbums, 1)
	require.Equal(t, 2, got.NewAlbumCount, "the total survives the cap")
	require.Len(t, got.TopAlbums, 1)
}

func TestDigestRepoEmptyPeriod(t *testing.T) {
	t.Parallel()

	pg, conn := newTestDB(t)
	seedDigestLibrary(t, conn)

	r := persistent.NewDigestRepo(pg)

	long := digestSince.Add(-365 * 24 * time.Hour)
	got, err := r.Summarize(context.Background(), &repo.DigestQuery{Since: long, Until: long.Add(time.Hour)})
	require.NoError(t, err)

	require.True(t, got.Quiet())
	require.Empty(t, got.NewAlbums)
	require.Equal(t, 5, got.LibraryAlbums, "the library is reported even when nothing arrived")
}
