package usecase_test

import (
	"context"
	"encoding/json"
	"sync"
	"testing"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/repo"
	eventsuc "github.com/AaronCheng1996/sendmemes-discord-bot/internal/usecase/events"
	"github.com/AaronCheng1996/sendmemes-discord-bot/pkg/logger"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

// eventRecorder is an EventPublisher that keeps what it was given.
type eventRecorder struct {
	mu     sync.Mutex
	types  []entity.EventType
	bodies []any
}

func (r *eventRecorder) Publish(_ context.Context, typ entity.EventType, data any) {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.types = append(r.types, typ)
	r.bodies = append(r.bodies, data)
}

func (r *eventRecorder) published() []entity.EventType {
	r.mu.Lock()
	defer r.mu.Unlock()

	return append([]entity.EventType(nil), r.types...)
}

// A sync publishes one event per album it changed, then sync.finished.
func TestSyncPublishesWhatChanged(t *testing.T) {
	t.Parallel()

	uc, source, albums, images, events := syncUseCase(t)
	rec := &eventRecorder{}
	uc.SetPublisher(rec)
	ctx := context.Background()

	album := entity.Album{ID: 1, Name: "New"}

	albums.EXPECT().Count(ctx, countQuery()).Return(3, nil)
	source.EXPECT().ListMedia(ctx).Return([]repo.MediaEntry{
		{FileID: 11, Name: "a.jpg", ParentFolderName: "New", ParentFolderID: 100, ParentPath: "Media/New", Kind: entity.MediaKindImage, Size: 10},
	}, nil)
	albums.EXPECT().ResolveByFolder(ctx, gomock.Any(), testDefaultSendMode).Return(album, repo.AlbumResolution{Created: true}, nil)
	images.EXPECT().UpsertByFileID(ctx, gomock.Any()).Return(true, nil)
	noCoverCleanup(ctx, albums, images, album, []int64{11})
	events.EXPECT().Insert(ctx, gomock.Any()).DoAndReturn(captureEvent(1))
	expectNothingMissing(albums)

	_, err := uc.SyncImages(ctx)
	require.NoError(t, err)
	require.Equal(t, []entity.EventType{entity.EventAlbumCreated, entity.EventSyncFinished}, rec.published())

	data, ok := rec.bodies[0].(entity.AlbumEventData)
	require.True(t, ok)
	require.Equal(t, 1, data.AlbumID)
	require.Equal(t, 1, data.NewImages)
}

// The first import publishes only its summary, as it posts nothing to Discord.
func TestSyncInitialImportPublishesOnlyTheSummary(t *testing.T) {
	t.Parallel()

	uc, source, albums, images, events := syncUseCase(t)
	rec := &eventRecorder{}
	uc.SetPublisher(rec)
	ctx := context.Background()

	album := entity.Album{ID: 1, Name: "First"}

	albums.EXPECT().Count(ctx, countQuery()).Return(0, nil)
	source.EXPECT().ListMedia(ctx).Return([]repo.MediaEntry{
		{FileID: 11, Name: "a.jpg", ParentFolderName: "First", ParentFolderID: 100, Kind: entity.MediaKindImage, Size: 10},
	}, nil)
	albums.EXPECT().ResolveByFolder(ctx, gomock.Any(), testDefaultSendMode).Return(album, repo.AlbumResolution{Created: true}, nil)
	images.EXPECT().UpsertByFileID(ctx, gomock.Any()).Return(true, nil)
	noCoverCleanup(ctx, albums, images, album, []int64{11})
	events.EXPECT().Insert(ctx, gomock.Any()).DoAndReturn(captureEvent(1))
	expectNothingMissing(albums)

	_, err := uc.SyncImages(ctx)
	require.NoError(t, err)
	require.Equal(t, []entity.EventType{entity.EventSyncFinished}, rec.published())
}

// Alerts reach the event outbox whether or not they go to Discord, and a
// recovery follows a published failure even with Discord switched off.
func TestAlertsArePublishedWithDiscordOff(t *testing.T) {
	t.Parallel()

	off := false
	uc, poster, _ := newAlerts(t, &entity.AppSettings{AlertsEnabled: &off}, "42")
	rec := &eventRecorder{}
	uc.SetPublisher(rec)

	uc.Raise(&entity.Alert{Source: "sync", Task: "empty scan", Summary: "nothing found"})
	uc.Resolve("sync", "empty scan")

	require.Empty(t, poster.posted)
	require.Equal(t, []entity.EventType{entity.EventAlertRaised, entity.EventAlertRecovered}, rec.published())
}

// A run that finishes is published; one still running is not.
func TestFinishedRunsArePublished(t *testing.T) {
	t.Parallel()

	store := NewMockEventsRepo(gomock.NewController(t))
	uc := eventsuc.New(store, logger.New("error"))

	store.EXPECT().Append(gomock.Any(), entity.EventRunFinished, gomock.Any()).DoAndReturn(
		func(_ context.Context, typ entity.EventType, data []byte) (entity.Event, error) {
			var body map[string]any
			require.NoError(t, json.Unmarshal(data, &body))
			require.Equal(t, "crawler", body["source"])
			require.Equal(t, "failed", body["status"])

			return entity.Event{ID: 1, Type: typ}, nil
		})

	uc.ObserveRun(&entity.TaskRun{ID: 5, Source: "crawler", Status: entity.TaskRunFailed})

	select {
	case <-uc.Published():
	default:
		t.Fatal("a stored event did not signal the dispatcher")
	}
}

// A client that is up to date is answered without reading any events, and a
// page is capped.
func TestEventFeed(t *testing.T) {
	t.Parallel()

	store := NewMockEventsRepo(gomock.NewController(t))
	uc := eventsuc.New(store, logger.New("error"))
	ctx := context.Background()

	store.EXPECT().LatestID(ctx).Return(int64(10), nil).Times(2)

	items, latest, err := uc.Feed(ctx, 10, nil, 50)
	require.NoError(t, err)
	require.Empty(t, items)
	require.Equal(t, int64(10), latest)

	types := []entity.EventType{entity.EventAlbumCreated}
	store.EXPECT().After(ctx, int64(3), types, eventsuc.MaxFeedLimit).Return([]entity.Event{{ID: 4}}, nil)

	items, _, err = uc.Feed(ctx, 3, types, 100000)
	require.NoError(t, err)
	require.Len(t, items, 1)
}
