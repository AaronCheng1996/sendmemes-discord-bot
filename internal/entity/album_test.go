package entity_test

import (
	"testing"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
	"github.com/stretchr/testify/require"
)

func TestParseAlbumSendMode(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		input   string
		want    entity.AlbumSendMode
		wantErr bool
	}{
		{name: "empty defaults to random", input: "", want: entity.AlbumSendModeRandom},
		{name: "whitespace defaults to random", input: "   ", want: entity.AlbumSendModeRandom},
		{name: "order", input: "Order", want: entity.AlbumSendModeOrder},
		{name: "random", input: "Random", want: entity.AlbumSendModeRandom},
		{name: "single", input: "Single", want: entity.AlbumSendModeSingle},
		{name: "video", input: "Video", want: entity.AlbumSendModeVideo},
		{name: "custom", input: "Custom", want: entity.AlbumSendModeCustom},
		{name: "trims surrounding whitespace", input: "  Video  ", want: entity.AlbumSendModeVideo},
		{name: "invalid returns error", input: "Bogus", wantErr: true},
		{name: "wrong case is invalid", input: "video", wantErr: true},
	}

	for _, tc := range tests {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got, err := entity.ParseAlbumSendMode(tc.input)
			if tc.wantErr {
				require.Error(t, err)
				require.Empty(t, string(got))
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.want, got)
		})
	}
}

func TestParseAlbumSendConfig(t *testing.T) {
	t.Parallel()

	falseVal := false
	trueVal := true

	tests := []struct {
		name    string
		input   string
		want    entity.AlbumSendConfig
		wantErr bool
	}{
		{name: "empty string is zero value", input: "", want: entity.AlbumSendConfig{}},
		{name: "empty object is zero value", input: "{}", want: entity.AlbumSendConfig{}},
		{
			name:  "all fields",
			input: `{"batch_size":5,"include_cover":false,"ordered":true,"caption":"hi {album}","nsfw":true}`,
			want: entity.AlbumSendConfig{
				BatchSize:    5,
				IncludeCover: &falseVal,
				Ordered:      true,
				Caption:      "hi {album}",
				NSFW:         true,
			},
		},
		{
			name:  "include_cover true is distinguishable from unset",
			input: `{"include_cover":true}`,
			want:  entity.AlbumSendConfig{IncludeCover: &trueVal},
		},
		{
			name:  "partial fields keep the rest zero",
			input: `{"batch_size":3}`,
			want:  entity.AlbumSendConfig{BatchSize: 3},
		},
		{name: "malformed JSON is an error", input: `{"batch_size":`, wantErr: true},
		{name: "wrong type is an error", input: `{"batch_size":"five"}`, wantErr: true},
	}

	for _, tc := range tests {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got, err := entity.ParseAlbumSendConfig(tc.input)
			if tc.wantErr {
				require.Error(t, err)
				require.Equal(t, entity.AlbumSendConfig{}, got)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.want, got)
		})
	}
}

func TestParseRuleSendMode(t *testing.T) {
	t.Parallel()

	got, err := entity.ParseRuleSendMode("  ")
	require.NoError(t, err)
	require.Empty(t, string(got), "empty means each album's own mode, not Random")

	got, err = entity.ParseRuleSendMode("Single")
	require.NoError(t, err)
	require.Equal(t, entity.AlbumSendModeSingle, got)

	_, err = entity.ParseRuleSendMode("single")
	require.Error(t, err)
}

// A batch change touches only the fields it names; null resets an
// inherit-able field, a zero value clears the rest, and an unknown field or a
// wrong type is an error instead of a silent no-op.
func TestAlbumSendConfigApplyPatch(t *testing.T) {
	t.Parallel()

	yes := true
	base := entity.AlbumSendConfig{BatchSize: 5, Caption: "hi", NSFW: true, UseEmbed: &yes, Ordered: true}

	got, err := base.ApplyPatch([]byte(`{"nsfw": false, "use_embed": null, "batch_size": 8}`))
	require.NoError(t, err)
	require.Equal(t, entity.AlbumSendConfig{BatchSize: 8, Caption: "hi", Ordered: true}, got)
	require.True(t, base.NSFW, "the receiver is not changed")

	got, err = base.ApplyPatch(nil)
	require.NoError(t, err)
	require.Equal(t, base, got)

	for _, bad := range []string{`{"nsfww": true}`, `{"batch_size": "8"}`, `[1]`} {
		_, err = base.ApplyPatch([]byte(bad))
		require.ErrorIs(t, err, entity.ErrInvalidSendConfigPatch, bad)
	}

	// Setting an inherit-able field the receiver already has must not write
	// through the pointer the two share.
	got, err = base.ApplyPatch([]byte(`{"use_embed": false}`))
	require.NoError(t, err)
	require.False(t, *got.UseEmbed)
	require.True(t, yes, "the receiver's boolean is not changed")
}

func TestAlbumSendConfigJSON(t *testing.T) {
	t.Parallel()

	var empty entity.AlbumSendConfig
	require.JSONEq(t, `{}`, empty.JSON())

	no := false
	cfg := entity.AlbumSendConfig{BatchSize: 3, IncludeCover: &no, NSFW: true}
	require.JSONEq(t, `{"batch_size":3,"include_cover":false,"nsfw":true}`, cfg.JSON())

	back, err := entity.ParseAlbumSendConfig(cfg.JSON())
	require.NoError(t, err)
	require.Equal(t, cfg, back)
}
