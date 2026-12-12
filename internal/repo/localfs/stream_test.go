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

// TestOpenMediaFindsNestedAlbums covers an album folder below a category
// folder (root/Games/Gacha/1.jpg). The album name alone says nothing about
// "Games", so the file used to be looked for at root/Gacha/1.jpg and never
// found — every viewer request and /media/* link for it failed.
func TestOpenMediaFindsNestedAlbums(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, "Games", "Gacha"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "Games", "Gacha", "1.jpg"), []byte("img"), 0o600))

	entries, err := New(root, "https://example.test").ListMedia(context.Background())
	require.NoError(t, err)
	require.Len(t, entries, 1)

	img := entity.Image{AlbumName: entries[0].ParentFolderName, URL: entries[0].Name, FileID: entries[0].FileID}

	// A fresh Source is a restarted bot: it has not walked yet and must do so
	// on demand rather than fall back to <album>/<file>.
	for name, src := range map[string]*Source{"after a walk": New(root, "https://example.test"), "fresh": New(root, "https://example.test")} {
		if name == "after a walk" {
			_, err := src.ListMedia(context.Background())
			require.NoError(t, err)
		}

		stream, err := src.OpenMedia(context.Background(), img, entity.MediaVariantOriginal, "")
		require.NoError(t, err, name)
		body, err := io.ReadAll(stream.Body)
		require.NoError(t, err)
		stream.Body.Close()
		require.Equal(t, "img", string(body), name)

		link, err := src.ResolveDownloadURL(context.Background(), img)
		require.NoError(t, err)
		require.Equal(t, "https://example.test/media/Games/Gacha/1.jpg", link, name)
	}
}
