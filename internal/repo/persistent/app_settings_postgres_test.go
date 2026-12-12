package persistent_test

import (
	"context"
	"testing"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/repo/persistent"
	"github.com/stretchr/testify/require"
)

func TestAppSettingsRepoKeepsAlertSettings(t *testing.T) {
	t.Parallel()

	pg, _ := newTestDB(t)
	r := persistent.NewAppSettingsRepo(pg)
	ctx := context.Background()

	// A row written before alerts existed reads as "never set".
	_, err := r.Upsert(ctx, entity.AppSettings{SyncInterval: "1h", IngestAPIKey: "k"})
	require.NoError(t, err)

	got, found, err := r.Get(ctx)
	require.NoError(t, err)
	require.True(t, found)
	require.Nil(t, got.AlertsEnabled)
	require.Empty(t, got.AlertChannelID)

	off := false
	got.AlertsEnabled, got.AlertChannelID = &off, "123456789012345678"
	saved, err := r.Upsert(ctx, got)
	require.NoError(t, err)
	require.NotNil(t, saved.AlertsEnabled)
	require.False(t, *saved.AlertsEnabled)
	require.Equal(t, "123456789012345678", saved.AlertChannelID)
	require.Equal(t, "k", saved.IngestAPIKey, "the rest of the row survives")

	got, _, err = r.Get(ctx)
	require.NoError(t, err)
	require.False(t, *got.AlertsEnabled)
	require.Equal(t, "123456789012345678", got.AlertChannelID)
}
