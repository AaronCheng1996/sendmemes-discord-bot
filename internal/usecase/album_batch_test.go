package usecase_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

// One change lands on every selected album, merged into what each already has:
// the mode is replaced, the named config fields are replaced, and every other
// field each album had survives. Repeated ids are saved once.
func TestUpdateAlbumsMergesIntoEachAlbum(t *testing.T) {
	t.Parallel()

	uc, m := adminUseCase(t)
	ctx := context.Background()

	m.albums.EXPECT().GetByID(ctx, 1).Return(entity.Album{
		ID: 1, Name: "a", SendMode: entity.AlbumSendModeOrder, SendConfigJSON: `{"caption":"keep me","batch_size":4}`,
	}, nil)
	m.albums.EXPECT().GetByID(ctx, 2).Return(entity.Album{ID: 2, Name: "b", SendMode: entity.AlbumSendModeRandom}, nil)

	saved := map[int]string{}

	m.albums.EXPECT().Update(ctx, gomock.Any(), gomock.Any()).Times(2).DoAndReturn(
		func(_ context.Context, id int, e entity.AlbumEdit) (entity.Album, error) {
			require.Equal(t, entity.AlbumSendModeSingle, e.SendMode)
			saved[id] = e.SendConfigJSON

			return entity.Album{ID: id, Name: e.Name, SendMode: e.SendMode, SendConfigJSON: e.SendConfigJSON}, nil
		})

	out, err := uc.UpdateAlbums(ctx, []int{1, 2, 1}, entity.AlbumBatchChange{
		SendMode: entity.AlbumSendModeSingle,
		Config:   json.RawMessage(`{"nsfw": true, "batch_size": 0}`),
	})
	require.NoError(t, err)
	require.Len(t, out, 2)
	require.JSONEq(t, `{"caption":"keep me","nsfw":true}`, saved[1])
	require.JSONEq(t, `{"nsfw":true}`, saved[2])
}

// Without a mode the albums keep their own.
func TestUpdateAlbumsKeepsEachModeWhenNoneIsGiven(t *testing.T) {
	t.Parallel()

	uc, m := adminUseCase(t)
	ctx := context.Background()

	m.albums.EXPECT().GetByID(ctx, 5).Return(entity.Album{ID: 5, Name: "v", SendMode: entity.AlbumSendModeVideo}, nil)
	m.albums.EXPECT().Update(ctx, 5, gomock.Any()).DoAndReturn(
		func(_ context.Context, id int, e entity.AlbumEdit) (entity.Album, error) {
			require.Equal(t, "v", e.Name)
			require.Equal(t, entity.AlbumSendModeVideo, e.SendMode)
			require.JSONEq(t, `{"ordered":true}`, e.SendConfigJSON)

			return entity.Album{ID: id}, nil
		})

	_, err := uc.UpdateAlbums(ctx, []int{5}, entity.AlbumBatchChange{Config: json.RawMessage(`{"ordered":true}`)})
	require.NoError(t, err)
}

// A display and an attributes change apply on their own, with no mode or
// config change beside them: the display is set, and the attributes merge
// key by key into what each album has.
func TestUpdateAlbumsSetsDisplayAndMergesAttributes(t *testing.T) {
	t.Parallel()

	uc, m := adminUseCase(t)
	ctx := context.Background()

	m.albums.EXPECT().GetByID(ctx, 7).Return(entity.Album{
		ID: 7, Name: "c", SendMode: entity.AlbumSendModeRandom,
		Attributes: json.RawMessage(`{"other":{"x":1},"mine":{"old":true}}`),
	}, nil)
	m.albums.EXPECT().Update(ctx, 7, gomock.Any()).DoAndReturn(
		func(_ context.Context, id int, e entity.AlbumEdit) (entity.Album, error) {
			require.NotNil(t, e.Display)
			require.Equal(t, entity.AlbumDisplay("my-renderer"), *e.Display)
			require.Equal(t, entity.AlbumSendModeRandom, e.SendMode)
			require.JSONEq(t, `{"other":{"x":1},"mine":{"new":1}}`, string(e.Attributes))

			return entity.Album{ID: id}, nil
		})

	display := entity.AlbumDisplay(" My-Renderer ")
	_, err := uc.UpdateAlbums(ctx, []int{7}, entity.AlbumBatchChange{
		Display:    &display,
		Attributes: json.RawMessage(`{"mine":{"new":1},"gone":null}`),
	})
	require.NoError(t, err)
}

// Every album is checked before any is written: a bad request, or one album
// that cannot be read, saves nothing at all.
func TestUpdateAlbumsWritesNothingOnABadBatch(t *testing.T) {
	t.Parallel()

	ctx := context.Background()

	for name, change := range map[string]entity.AlbumBatchChange{
		"nothing to change": {Config: json.RawMessage(`{}`)},
		"bad mode":          {SendMode: "Sometimes"},
		"unknown field":     {Config: json.RawMessage(`{"nsfww":true}`)},
		"bad display":       {Display: ptr(entity.AlbumDisplay("Not a renderer!"))},
		"attributes array":  {Attributes: json.RawMessage(`[1,2]`)},
	} {
		uc, _ := adminUseCase(t)
		_, err := uc.UpdateAlbums(ctx, []int{1}, change)
		require.Error(t, err, name)
	}

	uc, _ := adminUseCase(t)
	_, err := uc.UpdateAlbums(ctx, []int{0, -3}, entity.AlbumBatchChange{SendMode: entity.AlbumSendModeSingle})
	require.ErrorIs(t, err, entity.ErrInvalidAlbumBatch, "no real id selected")

	uc, m := adminUseCase(t)
	m.albums.EXPECT().GetByID(ctx, 1).Return(entity.Album{ID: 1, Name: "fine"}, nil)
	m.albums.EXPECT().GetByID(ctx, 2).Return(entity.Album{ID: 2, Name: "broken", SendConfigJSON: `{not json`}, nil)
	_, err = uc.UpdateAlbums(ctx, []int{1, 2}, entity.AlbumBatchChange{SendMode: entity.AlbumSendModeSingle})
	require.ErrorContains(t, err, `"broken"`)

	uc, m = adminUseCase(t)
	m.albums.EXPECT().GetByID(ctx, 1).Return(entity.Album{ID: 1}, nil)
	m.albums.EXPECT().GetByID(ctx, 99).Return(entity.Album{}, errBoom)
	_, err = uc.UpdateAlbums(ctx, []int{1, 99}, entity.AlbumBatchChange{SendMode: entity.AlbumSendModeSingle})
	require.ErrorIs(t, err, errBoom)
}

func ptr[T any](v T) *T { return &v }
