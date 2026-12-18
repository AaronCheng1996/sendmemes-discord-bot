package sync

import (
	"testing"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/repo"
	"github.com/stretchr/testify/require"
)

// Merge paths match whole segments, case ignored; the outer of two nested
// ones wins; a file directly in a merge folder, or outside every one, is
// left as it is.
func TestApplyMergePaths(t *testing.T) {
	t.Parallel()

	in := []repo.MediaEntry{
		{Name: "001.jpg", ParentFolderName: "Ch1", ParentFolderID: 11, ParentPath: "Root/Comics/Series/Vol1/Ch1"},
		{Name: "cover.jpg", ParentFolderName: "Series", ParentFolderID: 10, ParentPath: "Root/Comics/Series"},
		{Name: "a.jpg", ParentFolderName: "Ch1", ParentFolderID: 21, ParentPath: "Root/Comics/SeriesTwo/Ch1"},
		{Name: "b.jpg", ParentFolderName: "Loose", ParentFolderID: 31, ParentPath: "Root/Loose"},
	}

	out := applyMergePaths(in, []string{" /root/comics/series/vol1/ ", "ROOT/Comics/Series", ""})

	require.Equal(t, repo.MediaEntry{
		Name: "Vol1 - Ch1 - 001.jpg", ParentFolderName: "Series", ParentPath: "Root/Comics/Series",
	}, out[0])
	require.Equal(t, in[1], out[1])
	require.Equal(t, in[2], out[2], "SeriesTwo is not below Series")
	require.Equal(t, in[3], out[3])
	require.Equal(t, "001.jpg", in[0].Name, "the input is not modified")

	require.Equal(t, in, applyMergePaths(in, nil))
}
