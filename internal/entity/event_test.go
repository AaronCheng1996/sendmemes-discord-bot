package entity_test

import (
	"testing"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
	"github.com/stretchr/testify/require"
)

func TestParseEventTypes(t *testing.T) {
	t.Parallel()

	got, err := entity.ParseEventTypes([]string{"alert.raised", " album.created ", "", "alert.raised"})
	require.NoError(t, err)
	require.Equal(t, []entity.EventType{entity.EventAlbumCreated, entity.EventAlertRaised}, got)

	got, err = entity.ParseEventTypes(nil)
	require.NoError(t, err)
	require.Empty(t, got, "no types means every type")

	_, err = entity.ParseEventTypes([]string{"album.exploded"})
	require.ErrorIs(t, err, entity.ErrInvalidEventType)
}

// Every sync event that is recorded maps onto an event type that exists, so
// nothing a sync records is silently left out of the outbox.
func TestEverySyncEventHasAnEventType(t *testing.T) {
	t.Parallel()

	for _, s := range []string{
		entity.SyncEventAlbumCreated, entity.SyncEventFilesAdded, entity.SyncEventAlbumRenamed,
		entity.SyncEventAlbumMissing, entity.SyncEventFilesRemoved, entity.SyncEventFilesReplaced,
	} {
		typ, ok := entity.SyncEventType(s)
		require.True(t, ok, s)

		_, known := entity.LookupEvent(typ)
		require.True(t, known, typ)
	}
}

// The viewer's feed carries what changes the library and nothing about
// delivery or alerts.
func TestViewerEventTypes(t *testing.T) {
	t.Parallel()

	types := entity.ViewerEventTypes()
	require.Contains(t, types, entity.EventAlbumCreated)
	require.Contains(t, types, entity.EventAlbumUpdated)
	require.NotContains(t, types, entity.EventAlertRaised)
	require.NotContains(t, types, entity.EventRunFinished)
}

func TestWebhookInput(t *testing.T) {
	t.Parallel()

	name, url := " hook ", " https://example.com/in "
	w := entity.Webhook{Enabled: true}
	in := entity.WebhookInput{Name: &name, URL: &url, EventTypes: []string{"album.created"}}
	require.NoError(t, in.Apply(&w))
	require.Equal(t, "hook", w.Name)
	require.Equal(t, "https://example.com/in", w.URL)
	require.True(t, w.Wants(entity.EventAlbumCreated))
	require.False(t, w.Wants(entity.EventAlertRaised))

	every := entity.WebhookInput{EventTypes: []string{}}
	require.NoError(t, every.Apply(&w))
	require.True(t, w.Wants(entity.EventAlertRaised), "an empty list means every type")

	for _, bad := range []string{"", "example.com/in", "ftp://example.com", "https://"} {
		u := bad
		err := (&entity.WebhookInput{URL: &u}).Apply(&w)
		require.ErrorIs(t, err, entity.ErrInvalidWebhook, bad)
	}
}
