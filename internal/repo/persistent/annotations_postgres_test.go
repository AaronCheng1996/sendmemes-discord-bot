package persistent_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/repo/persistent"
	"github.com/stretchr/testify/require"
)

func annotation(id int, kind, status, data, text string) *entity.Annotation {
	a := &entity.Annotation{ImageID: id, Kind: kind, Status: status, Data: json.RawMessage(data), Text: text, Worker: "test"}
	if err := a.Normalize(); err != nil {
		panic(err)
	}

	return a
}

// A worker is offered the live files of its media kinds that have no result
// of its kind, and failed ones until they run out of attempts; another kind's
// results do not count.
func TestAnnotationsPending(t *testing.T) {
	t.Parallel()

	pg, conn := newTestDB(t)
	seedReadableLibrary(t, conn)

	r := persistent.NewAnnotationsRepo(pg)
	ctx := context.Background()

	pending := func(kinds ...string) []int {
		t.Helper()

		items, total, err := r.Pending(ctx, "tags", kinds, 50)
		require.NoError(t, err)
		require.Len(t, items, total)

		ids := make([]int, 0, len(items))
		for _, p := range items {
			ids = append(ids, p.ImageID)
		}

		return ids
	}

	require.Equal(t, []int{7, 3, 2, 1}, pending(entity.MediaKindImage))
	require.Equal(t, []int{7, 4, 3, 2, 1}, pending(entity.MediaKindImage, entity.MediaKindVideo))

	require.NoError(t, r.Save(ctx, annotation(1, "tags", entity.AnnotationDone, `{"tags":["cat"]}`, "cat")))
	require.NoError(t, r.Save(ctx, annotation(2, "nsfw", entity.AnnotationDone, `{"score":0.1}`, "")))
	require.Equal(t, []int{7, 3, 2}, pending(entity.MediaKindImage), "done is done; another kind does not count")

	for range entity.AnnotationMaxAttempts {
		require.Contains(t, pending(entity.MediaKindImage), 3)
		require.NoError(t, r.Save(ctx, annotation(3, "tags", entity.AnnotationFailed, "", "")))
	}

	require.NotContains(t, pending(entity.MediaKindImage), 3, "given up after its attempts")

	kinds, err := r.Kinds(ctx)
	require.NoError(t, err)
	require.Len(t, kinds, 2)
	require.Equal(t, entity.AnnotationKindStatus{Kind: "tags", Done: 1, Failed: 1, GivenUp: 1, UpdatedAt: kinds[1].UpdatedAt}, kinds[1])

	n, err := r.Reset(ctx, "tags", true)
	require.NoError(t, err)
	require.EqualValues(t, 1, n)
	require.Contains(t, pending(entity.MediaKindImage), 3)
}

// An album's done annotations are listed by file, and their text is found by
// the viewer's search alongside the text read off pictures, once per picture.
func TestAnnotationsListAndSearch(t *testing.T) {
	t.Parallel()

	pg, conn := newTestDB(t)
	seedReadableLibrary(t, conn)

	r := persistent.NewAnnotationsRepo(pg)
	texts := persistent.NewImageTextsRepo(pg)
	ctx := context.Background()

	require.NoError(t, r.Save(ctx, annotation(1, "tags", entity.AnnotationDone, `{"tags":["Shiba Inu"]}`, "Shiba Inu")))
	require.NoError(t, r.Save(ctx, annotation(2, "tags", entity.AnnotationDone, `{"tags":["cat"]}`, "cat")))
	require.NoError(t, r.Save(ctx, annotation(2, "nsfw", entity.AnnotationFailed, "", "")))
	_, err := texts.Save(ctx, done(2, "a cat says hi", ""))
	require.NoError(t, err)

	all, err := r.ListByAlbum(ctx, 1, "")
	require.NoError(t, err)
	require.Len(t, all, 2, "a failed result is not listed")
	require.JSONEq(t, `{"tags":["Shiba Inu"]}`, string(all[0].Data))

	byImage, err := r.ListByImage(ctx, 2)
	require.NoError(t, err)
	require.Len(t, byImage, 2)

	hits, total, err := texts.Search(ctx, entity.NormalizeSearchText("shiba"), 0, 10)
	require.NoError(t, err)
	require.Equal(t, 1, total)
	require.Equal(t, 1, hits[0].ImageID)

	hits, total, err = texts.Search(ctx, "cat", 0, 10)
	require.NoError(t, err)
	require.Equal(t, 1, total, "picture 2 matches twice and is listed once")
	require.Equal(t, "a cat says hi", hits[0].Text, "the text read off it wins")
}
