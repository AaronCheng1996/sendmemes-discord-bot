package sync

import (
	"strings"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/repo"
)

// mergeSeparator joins a merged file's subfolders to its own name, so the
// album's files sort by subfolder first and by name within one.
const mergeSeparator = " - "

// applyMergePaths files every entry below one of mergePaths under that
// folder's album (the album_merge_paths option). A comic kept as one folder
// per chapter is the case it is for: "Comic/Ch1/001.jpg" becomes "Ch1 -
// 001.jpg" in album "Comic".
//
// Paths are matched as delivery rules match them: whole segments, case
// ignored. When two merge paths nest, the outer one wins, since it already
// takes in everything the inner one would. An entry directly in a merge
// folder is left alone; it is already in that folder's album.
func applyMergePaths(entries []repo.MediaEntry, mergePaths []string) []repo.MediaEntry {
	if len(mergePaths) == 0 {
		return entries
	}

	merges := make([][]string, 0, len(mergePaths))
	for _, p := range mergePaths {
		if segs := pathSegments(p); len(segs) > 0 {
			merges = append(merges, segs)
		}
	}

	out := make([]repo.MediaEntry, len(entries))
	for i := range entries {
		out[i] = mergeEntry(entries[i], merges)
	}

	return out
}

// mergeEntry returns e as it belongs to the outermost of merges above its
// folder, or e unchanged when none is.
//
//nolint:gocritic // entries are passed by value throughout the sync
func mergeEntry(e repo.MediaEntry, merges [][]string) repo.MediaEntry {
	segs := pathSegments(e.ParentPath)

	depth := 0
	for _, m := range merges {
		if len(m) >= len(segs) || (depth > 0 && len(m) >= depth) {
			continue
		}

		if segmentsHavePrefix(segs, m) {
			depth = len(m)
		}
	}

	if depth == 0 {
		return e
	}

	parts := append(append([]string{}, segs[depth:]...), e.Name)
	e.Name = strings.Join(parts, mergeSeparator)
	// The walk's own spelling, not the option's, names the album.
	e.ParentFolderName = segs[depth-1]
	e.ParentPath = strings.Join(segs[:depth], "/")
	// The id was the subfolder's; the merge folder's is not known here.
	e.ParentFolderID = 0

	return e
}

// pathSegments splits a folder path into its non-empty segments.
func pathSegments(p string) []string {
	raw := strings.Split(strings.Trim(strings.TrimSpace(p), "/"), "/")

	segs := raw[:0]
	for _, s := range raw {
		if s != "" {
			segs = append(segs, s)
		}
	}

	return segs
}

// segmentsHavePrefix reports whether segs starts with prefix, case ignored.
func segmentsHavePrefix(segs, prefix []string) bool {
	if len(prefix) > len(segs) {
		return false
	}

	for i, p := range prefix {
		if !strings.EqualFold(segs[i], p) {
			return false
		}
	}

	return true
}
