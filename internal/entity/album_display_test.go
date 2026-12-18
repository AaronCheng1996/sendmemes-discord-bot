package entity_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
	"github.com/stretchr/testify/require"
)

func TestParseAlbumDisplay(t *testing.T) {
	t.Parallel()

	for in, want := range map[string]entity.AlbumDisplay{
		"":            entity.AlbumDisplayAuto,
		" auto ":      entity.AlbumDisplayAuto,
		"Grid":        entity.AlbumDisplayGrid,
		"reader":      entity.AlbumDisplayReader,
		"my.plugin-2": "my.plugin-2",
	} {
		got, err := entity.ParseAlbumDisplay(in)
		require.NoError(t, err, in)
		require.Equal(t, want, got, in)
	}

	for _, bad := range []string{"-leading", "has space", "slash/no", strings.Repeat("a", 65)} {
		_, err := entity.ParseAlbumDisplay(bad)
		require.ErrorIs(t, err, entity.ErrInvalidAlbumDisplay, bad)
	}
}

// Auto follows the send mode; anything set wins over it.
func TestEffectiveDisplay(t *testing.T) {
	t.Parallel()

	order := entity.Album{SendMode: entity.AlbumSendModeOrder}
	require.Equal(t, entity.AlbumDisplayReader, order.EffectiveDisplay())

	random := entity.Album{SendMode: entity.AlbumSendModeRandom}
	require.Equal(t, entity.AlbumDisplayGrid, random.EffectiveDisplay())

	unknown := entity.Album{SendMode: "Gone"}
	require.Equal(t, entity.AlbumDisplayGrid, unknown.EffectiveDisplay())

	set := entity.Album{SendMode: entity.AlbumSendModeOrder, Display: "my-renderer"}
	require.Equal(t, entity.AlbumDisplay("my-renderer"), set.EffectiveDisplay())
}

func TestNormalizeAlbumAttributes(t *testing.T) {
	t.Parallel()

	for _, empty := range []string{"", "  ", "null"} {
		got, err := entity.NormalizeAlbumAttributes(json.RawMessage(empty))
		require.NoError(t, err)
		require.JSONEq(t, `{}`, string(got))
	}

	got, err := entity.NormalizeAlbumAttributes(json.RawMessage(`{ "b": [1, 2], "a": {"x": "y"} }`))
	require.NoError(t, err)
	require.Equal(t, `{"a":{"x":"y"},"b":[1,2]}`, string(got), "compacted, keys sorted")

	for _, bad := range []string{`[1]`, `"text"`, `12`, `{"":1}`, `{bad json`} {
		_, err = entity.NormalizeAlbumAttributes(json.RawMessage(bad))
		require.ErrorIs(t, err, entity.ErrInvalidAlbumAttributes, bad)
	}

	big := `{"k":"` + strings.Repeat("x", entity.MaxAlbumAttributesBytes) + `"}`
	_, err = entity.NormalizeAlbumAttributes(json.RawMessage(big))
	require.ErrorIs(t, err, entity.ErrInvalidAlbumAttributes, "too large")
}

func TestMergeAlbumAttributes(t *testing.T) {
	t.Parallel()

	got, err := entity.MergeAlbumAttributes(
		json.RawMessage(`{"keep":1,"replace":{"a":1},"drop":true}`),
		json.RawMessage(`{"replace":{"b":2},"drop":null,"add":"x"}`),
	)
	require.NoError(t, err)
	require.JSONEq(t, `{"keep":1,"replace":{"b":2},"add":"x"}`, string(got))

	got, err = entity.MergeAlbumAttributes(nil, json.RawMessage(`{"a":1}`))
	require.NoError(t, err)
	require.JSONEq(t, `{"a":1}`, string(got))

	_, err = entity.MergeAlbumAttributes(json.RawMessage(`{}`), json.RawMessage(`[1]`))
	require.ErrorIs(t, err, entity.ErrInvalidAlbumAttributes)
}

func TestHasAttributes(t *testing.T) {
	t.Parallel()

	for raw, want := range map[string]bool{"": false, "{}": false, "null": false, `{"a":1}`: true} {
		a := entity.Album{Attributes: json.RawMessage(raw)}
		require.Equal(t, want, a.HasAttributes(), raw)
	}
}
