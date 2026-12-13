package persistent_test

import (
	"context"
	"testing"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/repo/persistent"
	"github.com/stretchr/testify/require"
)

// A rule's send-mode override is stored and read back on create, update and
// every read; an existing rule that predates it reads as "each album's own".
func TestDeliveryRulesSendModeRoundTrip(t *testing.T) {
	t.Parallel()

	pg, conn := newTestDB(t)
	r := persistent.NewDeliveryRulesRepo(pg)
	ctx := context.Background()

	mustExec(t, conn, `INSERT INTO delivery_rules (name, trigger_type, channel_id, send_interval) VALUES ('old', 'scheduled', 'c0', '6h')`)

	rules, err := r.List(ctx)
	require.NoError(t, err)
	require.Len(t, rules, 1)
	require.Empty(t, string(rules[0].SendMode))

	created, err := r.Create(ctx, entity.DeliveryRule{
		Name: "singles", TriggerType: entity.TriggerScheduled, ChannelID: "c1", SendInterval: "6h",
		HistorySize: 10, Enabled: true, Selection: entity.SelectionUniform, SendMode: entity.AlbumSendModeSingle,
	})
	require.NoError(t, err)
	require.Equal(t, entity.AlbumSendModeSingle, created.SendMode)

	created.SendMode = entity.AlbumSendModeVideo
	updated, err := r.Update(ctx, created)
	require.NoError(t, err)
	require.Equal(t, entity.AlbumSendModeVideo, updated.SendMode)

	got, err := r.GetByID(ctx, created.ID)
	require.NoError(t, err)
	require.Equal(t, entity.AlbumSendModeVideo, got.SendMode)

	active, err := r.ListActiveByTrigger(ctx, entity.TriggerScheduled)
	require.NoError(t, err)
	require.Len(t, active, 2)

	created.SendMode = "Sometimes"
	_, err = r.Update(ctx, created)
	require.Error(t, err, "the CHECK constraint backs up the use case's validation")
}

// The draw sees how many live videos each album holds, so a Video rule can
// skip the albums without one.
func TestAlbumsDrawCandidatesCountVideos(t *testing.T) {
	t.Parallel()

	pg, conn := newTestDB(t)
	seedReadableLibrary(t, conn)

	mustExec(t, conn, `INSERT INTO albums (id, name) VALUES (3, 'Clips')`)
	mustExec(t, conn, `INSERT INTO images (id, url, source, album_id, kind) VALUES
		(20, 'Memes/Clips/a.mp4', 'pcloud', 3, 'video'),
		(21, 'Memes/Clips/b.mp4', 'pcloud', 3, 'video')`)
	mustExec(t, conn, `INSERT INTO images (id, url, source, album_id, kind, deleted_at) VALUES
		(22, 'Memes/Clips/c.mp4', 'pcloud', 3, 'video', NOW())`)

	got, err := persistent.NewAlbumsRepo(pg).ListDrawCandidates(context.Background(), entity.AlbumPathFilter{})
	require.NoError(t, err)

	videos := map[int]int{}
	for _, c := range got {
		videos[c.AlbumID] = c.VideoCount
	}

	require.Equal(t, map[int]int{1: 1, 3: 2}, videos, "album 2 is missing; a deleted video does not count")
}
