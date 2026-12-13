package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
)

// maxAlbumBatch bounds one batch edit. The dashboard's largest page is far
// below it; the limit only stops a runaway request.
const maxAlbumBatch = 500

// emptyConfigJSON is an album send config with nothing set.
const emptyConfigJSON = "{}"

// UpdateAlbums lays one change over every album in ids and returns them as
// saved. Every album is read and checked before any is written, so a bad mode,
// an unknown config field or an id that does not exist writes nothing.
func (uc *UseCase) UpdateAlbums(ctx context.Context, ids []int, change entity.AlbumBatchChange) ([]entity.Album, error) {
	ids = uniqueIDs(ids)
	if len(ids) == 0 || len(ids) > maxAlbumBatch {
		return nil, fmt.Errorf("%w: select 1 to %d albums", entity.ErrInvalidAlbumBatch, maxAlbumBatch)
	}

	mode, patch, err := checkBatchChange(change)
	if err != nil {
		return nil, err
	}

	planned, err := uc.planAlbumBatch(ctx, ids, mode, patch)
	if err != nil {
		return nil, err
	}

	saved := make([]entity.Album, 0, len(planned))

	for i := range planned {
		a := &planned[i]

		out, uerr := uc.albums.Update(ctx, a.ID, a.Name, a.SendMode, a.SendConfigJSON)
		if uerr != nil {
			return saved, fmt.Errorf("UpdateAlbums - album %d (%d of %d saved before it): %w",
				a.ID, len(saved), len(planned), uerr)
		}

		saved = append(saved, out)
	}

	return saved, nil
}

// checkBatchChange validates a batch on its own, before any album is read, so
// a typo is reported as one rather than as a fault of whichever album came
// first. It returns the mode to set ("" keeps each album's) and the config
// patch (nil when the config is left alone).
func checkBatchChange(change entity.AlbumBatchChange) (entity.AlbumSendMode, json.RawMessage, error) {
	var mode entity.AlbumSendMode

	// Empty keeps each album's own mode, which is not the same as an album's
	// empty mode (Random), so it is checked here rather than through
	// normalizeAlbumSendMode.
	if strings.TrimSpace(string(change.SendMode)) != "" {
		m, err := entity.ParseAlbumSendMode(string(change.SendMode))
		if err != nil {
			return "", nil, fmt.Errorf("%w: %w", entity.ErrInvalidAlbumBatch, err)
		}

		mode = m
	}

	patch := json.RawMessage(bytes.TrimSpace(change.Config))
	if isEmptyPatch(patch) {
		patch = nil
	}

	if mode == "" && patch == nil {
		return "", nil, fmt.Errorf("%w: nothing to change", entity.ErrInvalidAlbumBatch)
	}

	var probe entity.AlbumSendConfig
	if _, err := probe.ApplyPatch(patch); err != nil {
		return "", nil, err
	}

	return mode, patch, nil
}

// planAlbumBatch reads every album and works out what each becomes, writing
// nothing.
func (uc *UseCase) planAlbumBatch(ctx context.Context, ids []int, mode entity.AlbumSendMode, patch json.RawMessage) ([]entity.Album, error) {
	planned := make([]entity.Album, 0, len(ids))

	for _, id := range ids {
		album, err := uc.albums.GetByID(ctx, id)
		if err != nil {
			return nil, fmt.Errorf("%w: album %d: %w", entity.ErrInvalidAlbumBatch, id, err)
		}

		cfg, err := entity.ParseAlbumSendConfig(album.SendConfigJSON)
		if err != nil {
			return nil, fmt.Errorf("%w: album %q has a send config that cannot be read; fix it on its own first",
				entity.ErrInvalidAlbumBatch, album.Name)
		}

		next, err := cfg.ApplyPatch(patch)
		if err != nil {
			return nil, err
		}

		if mode != "" {
			album.SendMode = mode
		}

		album.SendConfigJSON = next.JSON()
		planned = append(planned, album)
	}

	return planned, nil
}

// isEmptyPatch reports whether a config change changes nothing.
func isEmptyPatch(patch []byte) bool {
	switch string(patch) {
	case "", "null", emptyConfigJSON:
		return true
	default:
		return false
	}
}

// uniqueIDs drops zero, negative and repeated ids, keeping the first order.
func uniqueIDs(ids []int) []int {
	seen := make(map[int]struct{}, len(ids))
	out := make([]int, 0, len(ids))

	for _, id := range ids {
		if id <= 0 {
			continue
		}

		if _, dup := seen[id]; dup {
			continue
		}

		seen[id] = struct{}{}
		out = append(out, id)
	}

	return out
}
