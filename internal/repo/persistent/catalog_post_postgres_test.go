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

// seedCatalogLibrary lays out albums for the catalog tests:
//
//	1 Memes/Cats      two live files
//	2 Memes/Dogs      one live file
//	3 Games/Minecraft one live file
//	4 Memes/Empty     only a deleted file
//	5 Memes/Gone      missing, one live file
func seedCatalogLibrary(t *testing.T, conn *pgx.Conn) {
	t.Helper()

	gone := time.Now().Add(-time.Hour)

	mustExec(t, conn, `INSERT INTO albums (id, name, source_path) VALUES
		(1, 'Cats', 'Memes/Cats'), (2, 'Dogs', 'Memes/Dogs'), (3, 'Minecraft', 'Games/Minecraft'), (4, 'Empty', 'Memes/Empty')`)
	mustExec(t, conn, `INSERT INTO albums (id, name, source_path, missing_since) VALUES (5, 'Gone', 'Memes/Gone', $1)`, gone)

	file := func(id, albumID int, deleted *time.Time) {
		mustExec(t, conn, `INSERT INTO images (id, url, source, album_id, kind, deleted_at) VALUES ($1, $2, 'pcloud', $3, 'image', $4)`,
			id, "f"+string(rune('0'+id))+".jpg", albumID, deleted)
	}
	file(1, 1, nil)
	file(2, 1, nil)
	file(3, 2, nil)
	file(4, 3, nil)
	file(5, 4, &gone)
	file(6, 5, nil)
}

func albumIDs(albums []entity.Album) []int {
	ids := make([]int, 0, len(albums))
	for i := range albums {
		ids = append(ids, albums[i].ID)
	}

	return ids
}

// A forum's posts are found by album and by thread, replaced when an album
// gets a new post, kept apart from another forum's, and forgotten on request.
func TestCatalogPostsRoundTrip(t *testing.T) {
	t.Parallel()

	pg, conn := newTestDB(t)
	seedCatalogLibrary(t, conn)
	mustExec(t, conn, `INSERT INTO delivery_rules (id, name, trigger_type, channel_id) VALUES (7, 'catalog', 'catalog', 'forum-a')`)

	r := persistent.NewCatalogPostsRepo(pg)
	ctx := context.Background()

	_, found, err := r.Get(ctx, "forum-a", 1)
	require.NoError(t, err)
	require.False(t, found)

	require.NoError(t, r.Save(ctx, &entity.CatalogPost{ChannelID: "forum-a", AlbumID: 1, ThreadID: "t1", RuleID: 7}))
	require.NoError(t, r.Save(ctx, &entity.CatalogPost{ChannelID: "forum-b", AlbumID: 1, ThreadID: "t2"}))

	post, found, err := r.Get(ctx, "forum-a", 1)
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, "t1", post.ThreadID)
	require.Equal(t, int64(7), post.RuleID)

	post, found, err = r.GetByThread(ctx, "t2")
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, "forum-b", post.ChannelID)
	require.Zero(t, post.RuleID, "a post saved without a rule reads back as 0")

	// A post opened again after the old one was deleted takes its place.
	require.NoError(t, r.Save(ctx, &entity.CatalogPost{ChannelID: "forum-a", AlbumID: 1, ThreadID: "t3", RuleID: 7}))
	post, _, err = r.Get(ctx, "forum-a", 1)
	require.NoError(t, err)
	require.Equal(t, "t3", post.ThreadID)

	_, found, err = r.GetByThread(ctx, "t1")
	require.NoError(t, err)
	require.False(t, found, "the replaced thread is gone")

	posts, err := r.ListByAlbum(ctx, 1)
	require.NoError(t, err)
	require.Len(t, posts, 2)
}

// A post outlives the rule that opened it, and goes with its album; forgetting
// one is idempotent.
func TestCatalogPostsLifetime(t *testing.T) {
	t.Parallel()

	pg, conn := newTestDB(t)
	seedCatalogLibrary(t, conn)
	mustExec(t, conn, `INSERT INTO delivery_rules (id, name, trigger_type, channel_id) VALUES (7, 'catalog', 'catalog', 'forum-a')`)

	r := persistent.NewCatalogPostsRepo(pg)
	ctx := context.Background()

	require.NoError(t, r.Save(ctx, &entity.CatalogPost{ChannelID: "forum-a", AlbumID: 1, ThreadID: "t1", RuleID: 7}))
	require.NoError(t, r.Save(ctx, &entity.CatalogPost{ChannelID: "forum-b", AlbumID: 1, ThreadID: "t2"}))

	// Deleting the rule leaves its posts to the forum.
	mustExec(t, conn, `DELETE FROM delivery_rules WHERE id = 7`)

	post, found, err := r.Get(ctx, "forum-a", 1)
	require.NoError(t, err)
	require.True(t, found)
	require.Zero(t, post.RuleID)

	require.NoError(t, r.Delete(ctx, "forum-a", 1))
	require.NoError(t, r.Delete(ctx, "forum-a", 1), "forgetting twice is not an error")

	_, found, err = r.Get(ctx, "forum-a", 1)
	require.NoError(t, err)
	require.False(t, found)

	// Deleting the album takes its posts with it.
	mustExec(t, conn, `DELETE FROM images WHERE album_id = 1`)
	mustExec(t, conn, `DELETE FROM albums WHERE id = 1`)

	posts, err := r.ListByAlbum(ctx, 1)
	require.NoError(t, err)
	require.Empty(t, posts)
}

// What a backfill posts: albums in scope that hold a live file, are not
// missing and have no post in this forum yet, oldest first.
func TestCatalogPostsListUnposted(t *testing.T) {
	t.Parallel()

	pg, conn := newTestDB(t)
	seedCatalogLibrary(t, conn)

	r := persistent.NewCatalogPostsRepo(pg)
	ctx := context.Background()

	all, err := r.ListUnposted(ctx, "forum-a", entity.AlbumPathFilter{})
	require.NoError(t, err)
	require.Equal(t, []int{1, 2, 3}, albumIDs(all), "no empty album, no missing one")
	require.Equal(t, "Memes/Cats", all[0].SourcePath)

	require.NoError(t, r.Save(ctx, &entity.CatalogPost{ChannelID: "forum-a", AlbumID: 2, ThreadID: "t2"}))
	require.NoError(t, r.Save(ctx, &entity.CatalogPost{ChannelID: "forum-b", AlbumID: 3, ThreadID: "t3"}))

	all, err = r.ListUnposted(ctx, "forum-a", entity.AlbumPathFilter{})
	require.NoError(t, err)
	require.Equal(t, []int{1, 3}, albumIDs(all), "another forum's post does not count")

	memes, err := r.ListUnposted(ctx, "forum-a", entity.AlbumPathFilter{Mode: entity.AlbumFilterInclude, Paths: []string{"memes"}})
	require.NoError(t, err)
	require.Equal(t, []int{1}, albumIDs(memes))

	notMemes, err := r.ListUnposted(ctx, "forum-a", entity.AlbumPathFilter{Mode: entity.AlbumFilterExclude, Paths: []string{"Memes"}})
	require.NoError(t, err)
	require.Equal(t, []int{3}, albumIDs(notMemes))
}

// The catalog trigger is let through by the CHECK constraint.
func TestDeliveryRulesAcceptCatalogTrigger(t *testing.T) {
	t.Parallel()

	pg, _ := newTestDB(t)
	r := persistent.NewDeliveryRulesRepo(pg)

	created, err := r.Create(context.Background(), entity.DeliveryRule{
		Name: "catalog", TriggerType: entity.TriggerCatalog, ChannelID: "forum", HistorySize: 10,
		Enabled: true, Selection: entity.SelectionUniform, SendMode: entity.AlbumSendModeRandom,
	})
	require.NoError(t, err)
	require.Equal(t, entity.TriggerCatalog, created.TriggerType)
	require.Equal(t, entity.AlbumSendModeRandom, created.SendMode)
}
