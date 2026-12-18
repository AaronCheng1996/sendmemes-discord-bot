package usecase_test

import (
	"context"
	"testing"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/usecase/ratings"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

type ratingsMocks struct {
	messages *MockRatedMessagesRepo
	catalog  *MockCatalogPostsRepo
	albums   *MockAlbumsRepo
	settings *MockAppSettings
}

func ratingsUseCase(t *testing.T) (*ratings.UseCase, ratingsMocks) {
	t.Helper()

	ctl := gomock.NewController(t)
	m := ratingsMocks{
		messages: NewMockRatedMessagesRepo(ctl),
		catalog:  NewMockCatalogPostsRepo(ctl),
		albums:   NewMockAlbumsRepo(ctl),
		settings: NewMockAppSettings(ctl),
	}

	return ratings.New(m.messages, m.catalog, m.albums, m.settings), m
}

func TestRatingsReactOnTrackedPost(t *testing.T) {
	t.Parallel()

	uc, m := ratingsUseCase(t)
	ctx := context.Background()

	m.messages.EXPECT().AlbumFor(ctx, "m1").Return(7, true, nil)
	m.settings.EXPECT().Get(ctx).Return(entity.AppSettings{}, nil)
	m.albums.EXPECT().IncrRating(ctx, 7).Return(nil)

	albumID, counted, err := uc.React(ctx, entity.Reaction{ChannelID: "c1", MessageID: "m1", EmojiName: "🤔"})
	require.NoError(t, err)
	require.Equal(t, 7, albumID)
	require.True(t, counted, "with no emoji list, any reaction counts")
}

func TestRatingsReactWithAnEmojiThatDoesNotCount(t *testing.T) {
	t.Parallel()

	uc, m := ratingsUseCase(t)
	ctx := context.Background()

	m.messages.EXPECT().AlbumFor(ctx, "m1").Return(7, true, nil)
	m.settings.EXPECT().Get(ctx).Return(entity.AppSettings{Options: entity.AppOptions{RatingEmojis: []string{"👍"}}}, nil)

	albumID, counted, err := uc.React(ctx, entity.Reaction{ChannelID: "c1", MessageID: "m1", EmojiName: "👎"})
	require.NoError(t, err)
	require.Equal(t, 7, albumID)
	require.False(t, counted)
}

func TestRatingsReactOnCatalogPost(t *testing.T) {
	t.Parallel()

	uc, m := ratingsUseCase(t)
	ctx := context.Background()

	// A forum post's first message has the thread's id, which is how the
	// catalog finds it.
	m.messages.EXPECT().AlbumFor(ctx, "t1").Return(0, false, nil)
	m.catalog.EXPECT().GetByThread(ctx, "t1").Return(entity.CatalogPost{AlbumID: 9}, true, nil)
	m.settings.EXPECT().Get(ctx).Return(entity.AppSettings{}, nil)
	m.albums.EXPECT().IncrRating(ctx, 9).Return(nil)

	albumID, counted, err := uc.React(ctx, entity.Reaction{ChannelID: "t1", MessageID: "t1", EmojiName: "👍"})
	require.NoError(t, err)
	require.Equal(t, 9, albumID)
	require.True(t, counted)
}

func TestRatingsReactOnAnUnrelatedMessage(t *testing.T) {
	t.Parallel()

	uc, m := ratingsUseCase(t)
	ctx := context.Background()

	// Not tracked, and not a post's first message: the catalog is not asked.
	m.messages.EXPECT().AlbumFor(ctx, "m2").Return(0, false, nil)

	albumID, counted, err := uc.React(ctx, entity.Reaction{ChannelID: "c1", MessageID: "m2", EmojiName: "👍"})
	require.NoError(t, err)
	require.Zero(t, albumID)
	require.False(t, counted)
}

func TestRatingsTrackSkipsBlankInput(t *testing.T) {
	t.Parallel()

	uc, m := ratingsUseCase(t)
	ctx := context.Background()

	require.NoError(t, uc.Track(ctx, " ", 3))
	require.NoError(t, uc.Track(ctx, "m1", 0))

	m.messages.EXPECT().Track(ctx, "m1", 3).Return(nil)
	require.NoError(t, uc.Track(ctx, "m1", 3))
}
