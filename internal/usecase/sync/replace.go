package sync

import (
	"context"
	"fmt"
	"path"
	"strings"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/repo"
)

// replacement pairs a file a walk found for the first time (an index into
// the fresh entries) with a row whose file the same walk no longer found (an
// index into the removed rows).
type replacement struct{ entry, row int }

// pairReplacements matches the new files with the gone ones that share a
// name up to the extension, case ignored: photo.gif replaced by photo.webp,
// or a file deleted and uploaded again. A name is paired only when exactly
// one new file and exactly one gone row have it, so two candidates never
// compete for one row. Pairs come in the order the walk reported the files.
func pairReplacements(fresh []repo.MediaEntry, removed []entity.Image) []replacement {
	if len(fresh) == 0 || len(removed) == 0 {
		return nil
	}

	gone := make(map[string][]int, len(removed))
	for j := range removed {
		addStem(gone, removed[j].URL, j)
	}
	found := make(map[string][]int, len(fresh))
	for i := range fresh {
		addStem(found, fresh[i].Name, i)
	}

	var out []replacement
	for i := range fresh {
		s := fileStem(fresh[i].Name)
		if len(found[s]) == 1 && len(gone[s]) == 1 {
			out = append(out, replacement{entry: i, row: gone[s][0]})
		}
	}
	return out
}

// addStem files index under name's stem. A name that is nothing but an
// extension has no stem to match and is left out.
func addStem(index map[string][]int, name string, i int) {
	if s := fileStem(name); s != "" {
		index[s] = append(index[s], i)
	}
}

// fileStem is a file name without its extension, lower-cased: the part a
// file keeps when it is converted to another format.
func fileStem(name string) string {
	return strings.ToLower(strings.TrimSuffix(name, path.Ext(name)))
}

// adoptReplacements hands every gone file's row to the new file that
// replaced it, and returns what is left on either side: the files that are
// really new, and the rows whose files are really gone. A pair the
// repository declines stays on both sides, reported as before.
func (uc *UseCase) adoptReplacements(ctx context.Context, albumID int, fresh []repo.MediaEntry, removed []entity.Image, st *albumSyncStats) ([]repo.MediaEntry, []entity.Image, error) {
	pairs := pairReplacements(fresh, removed)
	if len(pairs) == 0 {
		return fresh, removed, nil
	}

	adoptedEntries := make(map[int]bool, len(pairs))
	adoptedRows := make(map[int]bool, len(pairs))
	for _, p := range pairs {
		entry := &fresh[p.entry]
		ok, err := uc.images.ReplaceFile(ctx, removed[p.row].ID, uc.image(albumID, entry))
		if err != nil {
			return nil, nil, fmt.Errorf("SyncUseCase - SyncImages - ReplaceFile %q: %w", entry.Name, err)
		}
		if !ok {
			continue
		}
		adoptedEntries[p.entry] = true
		adoptedRows[p.row] = true
		st.countReplaced(entry)
	}

	restFresh := make([]repo.MediaEntry, 0, len(fresh)-len(adoptedEntries))
	for i := range fresh {
		if !adoptedEntries[i] {
			restFresh = append(restFresh, fresh[i])
		}
	}
	restRemoved := make([]entity.Image, 0, len(removed)-len(adoptedRows))
	for j := range removed {
		if !adoptedRows[j] {
			restRemoved = append(restRemoved, removed[j])
		}
	}
	return restFresh, restRemoved, nil
}

// countReplaced records a file that took over a gone file's row.
func (st *albumSyncStats) countReplaced(entry *repo.MediaEntry) {
	if entry.Kind == entity.MediaKindVideo {
		st.replacedVideos++
	} else {
		st.replacedImages++
	}
	if len(st.replacedNames) < maxEventFileNames {
		st.replacedNames = append(st.replacedNames, entry.Name)
	}
}
