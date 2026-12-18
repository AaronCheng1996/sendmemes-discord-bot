package usecase_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

// A client that predates display and attributes leaves them out, and the
// update must then keep the album's own rather than clear them.
func TestUpdateAlbumKeepsDisplayAndAttributesWhenLeftOut(t *testing.T) {
	t.Parallel()

	uc, m := adminUseCase(t)
	ctx := context.Background()

	m.albums.EXPECT().Update(ctx, 3, gomock.Any()).DoAndReturn(
		func(_ context.Context, id int, e entity.AlbumEdit) (entity.Album, error) {
			require.Nil(t, e.Display)
			require.Nil(t, e.Attributes)
			require.Equal(t, "{}", e.SendConfigJSON)

			return entity.Album{ID: id}, nil
		})

	_, err := uc.UpdateAlbum(ctx, 3, entity.AlbumEdit{Name: " n ", SendMode: entity.AlbumSendModeRandom})
	require.NoError(t, err)
}

// Given ones are normalized before they are stored.
func TestUpdateAlbumNormalizesDisplayAndAttributes(t *testing.T) {
	t.Parallel()

	uc, m := adminUseCase(t)
	ctx := context.Background()

	m.albums.EXPECT().Update(ctx, 3, gomock.Any()).DoAndReturn(
		func(_ context.Context, id int, e entity.AlbumEdit) (entity.Album, error) {
			require.Equal(t, "n", e.Name)
			require.Equal(t, entity.AlbumDisplayReader, *e.Display)
			require.JSONEq(t, `{"p":{"a":1}}`, string(e.Attributes))

			return entity.Album{ID: id}, nil
		})

	_, err := uc.UpdateAlbum(ctx, 3, entity.AlbumEdit{
		Name: " n ", SendMode: entity.AlbumSendModeRandom,
		Display: ptr(entity.AlbumDisplay("Reader")), Attributes: json.RawMessage(` {"p": {"a": 1}} `),
	})
	require.NoError(t, err)
}

func TestCreateAlbumRefusesBadDisplayOrAttributes(t *testing.T) {
	t.Parallel()

	uc, _ := adminUseCase(t)
	ctx := context.Background()

	_, err := uc.CreateAlbum(ctx, entity.AlbumEdit{Name: "n", Display: ptr(entity.AlbumDisplay("no spaces allowed"))})
	require.ErrorIs(t, err, entity.ErrInvalidAlbumDisplay)

	_, err = uc.CreateAlbum(ctx, entity.AlbumEdit{Name: "n", Attributes: json.RawMessage(`"text"`)})
	require.ErrorIs(t, err, entity.ErrInvalidAlbumAttributes)
}
