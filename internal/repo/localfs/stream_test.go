package localfs

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/repo"
	"github.com/stretchr/testify/require"
)

func TestParseByteRange(t *testing.T) {
	t.Parallel()

	const size = 100
	cases := []struct {
		header     string
		start, end int64
		err        error
	}{
		{header: "bytes=0-9", start: 0, end: 9},
		{header: "bytes=90-", start: 90, end: 99},
		{header: "bytes=-10", start: 90, end: 99},
		{header: "bytes=-500", start: 0, end: 99}, // suffix longer than the file
		{header: "bytes=50-500", start: 50, end: 99},
		{header: "bytes=0-1", start: 0, end: 1}, // Safari's probe
		{header: "bytes=100-", err: repo.ErrUnsatisfiableRange},
		{header: "bytes=-0", err: repo.ErrUnsatisfiableRange},
		{header: "bytes=0-1,5-6", err: errMalformedRange},
		{header: "items=0-1", err: errMalformedRange},
		{header: "bytes=9-1", err: errMalformedRange},
		{header: "bytes=x-1", err: errMalformedRange},
	}
	for _, tc := range cases {
		start, end, err := parseByteRange(tc.header, size)
		if tc.err != nil {
			require.ErrorIs(t, err, tc.err, tc.header)
			continue
		}
		require.NoError(t, err, tc.header)
		require.Equal(t, tc.start, start, tc.header)
		require.Equal(t, tc.end, end, tc.header)
	}
}

func TestOpenMediaHonorsRanges(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, "AlbumA"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "AlbumA", "clip.mp4"), []byte("0123456789"), 0o600))

	src := New(root, "https://example.test")
	img := entity.Image{AlbumName: "AlbumA", URL: "clip.mp4"}

	whole, err := src.OpenMedia(context.Background(), img, entity.MediaVariantOriginal, "")
	require.NoError(t, err)
	body, err := io.ReadAll(whole.Body)
	require.NoError(t, err)
	whole.Body.Close()
	require.Equal(t, "0123456789", string(body))
	require.Equal(t, "video/mp4", whole.ContentType)
	require.False(t, whole.Partial)
	require.True(t, whole.Ranged)

	part, err := src.OpenMedia(context.Background(), img, entity.MediaVariantOriginal, "bytes=2-4")
	require.NoError(t, err)
	body, err = io.ReadAll(part.Body)
	require.NoError(t, err)
	part.Body.Close()
	require.Equal(t, "234", string(body))
	require.True(t, part.Partial)
	require.Equal(t, int64(3), part.ContentLength)
	require.Equal(t, "bytes 2-4/10", part.ContentRange)

	// A range the source will not honor falls back to the whole file.
	multi, err := src.OpenMedia(context.Background(), img, entity.MediaVariantOriginal, "bytes=0-1,4-5")
	require.NoError(t, err)
	multi.Body.Close()
	require.False(t, multi.Partial)

	_, err = src.OpenMedia(context.Background(), img, entity.MediaVariantOriginal, "bytes=50-")
	require.True(t, errors.Is(err, repo.ErrUnsatisfiableRange))
}

func TestOpenMediaStaysInsideRoot(t *testing.T) {
	t.Parallel()

	src := New(t.TempDir(), "https://example.test")
	_, err := src.OpenMedia(context.Background(), entity.Image{AlbumName: "..", URL: "../etc/passwd"}, entity.MediaVariantOriginal, "")
	require.Error(t, err)
}
