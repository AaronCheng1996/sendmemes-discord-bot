package persistent_test

import (
	"context"
	"testing"
	"time"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/repo/persistent"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/require"
)

// seedReadableLibrary builds pictures the reader should and should not see:
//
//	1..3  album 1 (live), pictures            readable
//	4     album 1, video                       not a picture
//	5     album 1, picture, deleted            gone
//	6     album 2 (missing), picture           album gone
//	7     no album, picture                    readable, but never a search hit
//	8     album 1, picture, source 'url'       not a managed source
func seedReadableLibrary(t *testing.T, conn *pgx.Conn) {
	t.Helper()

	gone := time.Now().Add(-time.Hour)

	mustExec(t, conn, `INSERT INTO albums (id, name) VALUES (1, 'Live')`)
	mustExec(t, conn, `INSERT INTO albums (id, name, missing_since) VALUES (2, 'Gone', $1)`, gone)

	image := func(id int, albumID *int, kind, source string, deleted *time.Time) {
		mustExec(t, conn, `INSERT INTO images (id, url, source, album_id, kind, deleted_at)
			VALUES ($1, $2, $3, $4, $5, $6)`, id, "Memes/Live/f"+string(rune('0'+id))+".jpg", source, albumID, kind, deleted)
	}
	one, two := 1, 2
	image(1, &one, entity.MediaKindImage, entity.MediaSourcePCloud, nil)
	image(2, &one, entity.MediaKindImage, entity.MediaSourcePCloud, nil)
	image(3, &one, entity.MediaKindImage, entity.MediaSourceLocal, nil)
	image(4, &one, entity.MediaKindVideo, entity.MediaSourcePCloud, nil)
	image(5, &one, entity.MediaKindImage, entity.MediaSourcePCloud, &gone)
	image(6, &two, entity.MediaKindImage, entity.MediaSourcePCloud, nil)
	image(7, nil, entity.MediaKindImage, entity.MediaSourcePCloud, nil)
	image(8, &one, entity.MediaKindImage, "url", nil)
}

func done(id int, text, hant string) *entity.ImageText {
	return &entity.ImageText{ImageID: id, Status: entity.ImageTextDone, Text: text, TextHant: hant, Engine: "test"}
}

func TestImageTextsPendingOnlyOffersReadablePictures(t *testing.T) {
	t.Parallel()

	pg, conn := newTestDB(t)
	seedReadableLibrary(t, conn)

	r := persistent.NewImageTextsRepo(pg)
	ctx := context.Background()

	items, total, err := r.Pending(ctx, 2)
	require.NoError(t, err)
	require.Equal(t, 4, total, "1, 2, 3 and 7")
	require.Equal(t, []int{7, 3}, []int{items[0].ImageID, items[1].ImageID}, "newest first")
	require.Equal(t, "f3.jpg", items[1].Name)

	// Read one; fail another until it runs out of attempts.
	saved, err := r.Save(ctx, done(7, "", ""))
	require.NoError(t, err)
	require.True(t, saved)

	failed := &entity.ImageText{ImageID: 3, Status: entity.ImageTextFailed, Engine: "test", Error: "boom"}
	for range entity.ImageTextMaxAttempts - 1 {
		_, err = r.Save(ctx, failed)
		require.NoError(t, err)
	}

	_, total, err = r.Pending(ctx, 10)
	require.NoError(t, err)
	require.Equal(t, 3, total, "a failed picture with attempts left is still pending")

	_, err = r.Save(ctx, failed)
	require.NoError(t, err)

	items, total, err = r.Pending(ctx, 10)
	require.NoError(t, err)
	require.Equal(t, 2, total, "given up after the last attempt")
	require.Equal(t, []int{2, 1}, []int{items[0].ImageID, items[1].ImageID})

	status, err := r.Status(ctx)
	require.NoError(t, err)
	require.Equal(t, entity.ImageTextStatus{Images: 4, Done: 1, WithText: 0, GivenUp: 1, Pending: 2}, status)

	// Resetting the failed rows brings picture 3 back with fresh attempts.
	n, err := r.Reset(ctx, true)
	require.NoError(t, err)
	require.Equal(t, int64(1), n)

	_, total, err = r.Pending(ctx, 10)
	require.NoError(t, err)
	require.Equal(t, 3, total)
}

// A person's correction wins: the reader cannot overwrite it, and a full
// reset leaves it in place.
func TestImageTextsEditedRowsSurviveTheReader(t *testing.T) {
	t.Parallel()

	pg, conn := newTestDB(t)
	seedReadableLibrary(t, conn)

	r := persistent.NewImageTextsRepo(pg)
	ctx := context.Background()

	_, err := r.Save(ctx, done(1, "错字", "錯字"))
	require.NoError(t, err)

	edited, err := r.SaveEdited(ctx, 1, "正確的字")
	require.NoError(t, err)
	require.True(t, edited.Edited)
	require.Equal(t, entity.ImageTextEngineManual, edited.Engine)
	require.Empty(t, edited.TextHant)

	saved, err := r.Save(ctx, done(1, "又錯了", ""))
	require.NoError(t, err)
	require.False(t, saved)

	n, err := r.Reset(ctx, false)
	require.NoError(t, err)
	require.Zero(t, n)

	got, err := r.Get(ctx, 1)
	require.NoError(t, err)
	require.Equal(t, "正確的字", got.Text)

	_, err = r.Get(ctx, 2)
	require.ErrorIs(t, err, entity.ErrImageTextNotFound)
}

func TestImageTextsSearch(t *testing.T) {
	t.Parallel()

	pg, conn := newTestDB(t)
	seedReadableLibrary(t, conn)

	r := persistent.NewImageTextsRepo(pg)
	ctx := context.Background()

	for _, row := range []*entity.ImageText{
		done(1, "When you\nsee it", ""),
		done(2, "这是软件", "這是軟體"),
		done(3, "100% 真實", ""),
		done(6, "when you", ""), // album missing
		done(7, "when you", ""), // no album
	} {
		_, err := r.Save(ctx, row)
		require.NoError(t, err)
	}

	search := func(q string) []int {
		t.Helper()

		hits, total, err := r.Search(ctx, entity.NormalizeSearchText(q), 0, 10)
		require.NoError(t, err)
		require.Len(t, hits, total)

		ids := make([]int, 0, len(hits))
		for _, h := range hits {
			ids = append(ids, h.ImageID)
		}

		return ids
	}

	require.Equal(t, []int{1}, search("WHEN YOU see"), "across a line break, any case")
	require.Equal(t, []int{2}, search("軟體"), "Traditional finds a Simplified picture")
	require.Equal(t, []int{2}, search("软件"))
	require.Empty(t, search("件這"), "no match across the two renderings")
	require.Equal(t, []int{3}, search("100%"), "a wildcard character is literal")
	require.Empty(t, search("_"))
	require.Empty(t, search("   "))

	hits, _, err := r.Search(ctx, "whenyou", 0, 10)
	require.NoError(t, err)
	require.Equal(t, 1, hits[0].AlbumID)
}

// Reading chosen pictures again clears just those rows, failed or done, and
// leaves a person's correction alone.
func TestImageTextsResetImages(t *testing.T) {
	t.Parallel()

	pg, conn := newTestDB(t)
	seedReadableLibrary(t, conn)

	r := persistent.NewImageTextsRepo(pg)
	ctx := context.Background()

	for _, id := range []int{1, 2, 3} {
		_, err := r.Save(ctx, done(id, "text", ""))
		require.NoError(t, err)
	}

	_, err := r.Save(ctx, &entity.ImageText{ImageID: 8, Status: entity.ImageTextFailed, Error: "boom", Engine: "test"})
	require.NoError(t, err)
	_, err = r.SaveEdited(ctx, 3, "fixed by hand")
	require.NoError(t, err)

	n, err := r.ResetImages(ctx, []int{2, 3, 8, 404})
	require.NoError(t, err)
	require.Equal(t, int64(2), n, "2 and 8 go; 3 was corrected; 404 has no row")

	for id, kept := range map[int]bool{1: true, 2: false, 3: true, 8: false} {
		_, gerr := r.Get(ctx, id)
		if kept {
			require.NoError(t, gerr, id)
		} else {
			require.ErrorIs(t, gerr, entity.ErrImageTextNotFound, id)
		}
	}

	n, err = r.ResetImages(ctx, nil)
	require.NoError(t, err)
	require.Zero(t, n)
}
