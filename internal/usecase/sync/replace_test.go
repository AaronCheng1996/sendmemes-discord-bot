package sync

import (
	"testing"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/repo"
	"github.com/stretchr/testify/require"
)

// A new file replaces a gone one when exactly one of each shares the name up
// to the extension, case ignored; anything less certain is left alone.
func TestPairReplacements(t *testing.T) {
	t.Parallel()

	entries := func(names ...string) []repo.MediaEntry {
		out := make([]repo.MediaEntry, len(names))
		for i, n := range names {
			out[i] = repo.MediaEntry{FileID: int64(i + 1), Name: n}
		}
		return out
	}
	rows := func(names ...string) []entity.Image {
		out := make([]entity.Image, len(names))
		for i, n := range names {
			out[i] = entity.Image{ID: 100 + i, URL: n}
		}
		return out
	}

	cases := []struct {
		name    string
		fresh   []repo.MediaEntry
		removed []entity.Image
		want    []replacement
	}{
		{"converted", entries("a.webp", "new.jpg"), rows("old.png", "A.GIF"), []replacement{{entry: 0, row: 1}}},
		{"uploaded again", entries("a.gif"), rows("a.gif"), []replacement{{entry: 0, row: 0}}},
		{"two new files claim one name", entries("a.webp", "a.mp4"), rows("a.gif"), nil},
		{"two gone files share a name", entries("a.webp"), rows("a.gif", "a.png"), nil},
		{"merged subfolders keep their prefix", entries("sub · a.webp"), rows("a.gif"), nil},
		{"nothing new", nil, rows("a.gif"), nil},
		{"nothing gone", entries("a.webp"), nil, nil},
	}
	for _, c := range cases {
		require.Equal(t, c.want, pairReplacements(c.fresh, c.removed), c.name)
	}
}
