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

	change, err := checkBatchChange(change)
	if err != nil {
		return nil, err
	}

	planned, err := uc.planAlbumBatch(ctx, ids, change)
	if err != nil {
		return nil, err
	}

	saved := make([]entity.Album, 0, len(planned))

	for i := range planned {
		a := &planned[i]

		out, uerr := uc.albums.Update(ctx, a.ID, entity.AlbumEdit{
			Name: a.Name, SendMode: a.SendMode, SendConfigJSON: a.SendConfigJSON,
			Display: &a.Display, Attributes: a.Attributes,
		})
		if uerr != nil {
			return saved, fmt.Errorf("UpdateAlbums - album %d (%d of %d saved before it): %w",
				a.ID, len(saved), len(planned), uerr)
		}

		saved = append(saved, out)
		uc.publishAlbum(ctx, entity.EventAlbumUpdated, &out)
	}

	return saved, nil
}

// checkBatchChange validates a batch on its own, before any album is read, so
// a typo is reported as one rather than as a fault of whichever album came
// first. It returns the change normalized: SendMode "" keeps each album's,
// and Config and Attributes are nil when they are left alone.
func checkBatchChange(change entity.AlbumBatchChange) (entity.AlbumBatchChange, error) {
	var out entity.AlbumBatchChange

	// Empty keeps each album's own mode, which is not the same as an album's
	// empty mode (Random), so it is checked here rather than through
	// normalizeAlbumSendMode.
	if strings.TrimSpace(string(change.SendMode)) != "" {
		m, err := entity.ParseAlbumSendMode(string(change.SendMode))
		if err != nil {
			return out, fmt.Errorf("%w: %w", entity.ErrInvalidAlbumBatch, err)
		}

		out.SendMode = m
	}

	if err := checkBatchViewerChange(change, &out); err != nil {
		return out, err
	}

	if patch := json.RawMessage(bytes.TrimSpace(change.Config)); !isEmptyPatch(patch) {
		out.Config = patch
	}

	if out.SendMode == "" && out.Display == nil && out.Config == nil && out.Attributes == nil {
		return out, fmt.Errorf("%w: nothing to change", entity.ErrInvalidAlbumBatch)
	}

	var probe entity.AlbumSendConfig
	if _, err := probe.ApplyPatch(out.Config); err != nil {
		return out, err
	}

	return out, nil
}

// checkBatchViewerChange checks the display and attributes parts of a batch,
// writing the normalized values into out.
func checkBatchViewerChange(change entity.AlbumBatchChange, out *entity.AlbumBatchChange) error {
	if change.Display != nil {
		d, err := entity.ParseAlbumDisplay(string(*change.Display))
		if err != nil {
			return fmt.Errorf("%w: %w", entity.ErrInvalidAlbumBatch, err)
		}

		out.Display = &d
	}

	if patch := json.RawMessage(bytes.TrimSpace(change.Attributes)); !isEmptyPatch(patch) {
		// Probing against nothing catches a patch that is not an object.
		if _, err := entity.MergeAlbumAttributes(nil, patch); err != nil {
			return fmt.Errorf("%w: %w", entity.ErrInvalidAlbumBatch, err)
		}

		out.Attributes = patch
	}

	return nil
}

// planAlbumBatch reads every album and works out what each becomes, writing
// nothing.
func (uc *UseCase) planAlbumBatch(ctx context.Context, ids []int, change entity.AlbumBatchChange) ([]entity.Album, error) {
	planned := make([]entity.Album, 0, len(ids))

	for _, id := range ids {
		album, err := uc.albums.GetByID(ctx, id)
		if err != nil {
			return nil, fmt.Errorf("%w: album %d: %w", entity.ErrInvalidAlbumBatch, id, err)
		}

		if err := applyBatchChange(&album, &change); err != nil {
			return nil, err
		}

		planned = append(planned, album)
	}

	return planned, nil
}

// applyBatchChange lays a checked change over one album in memory.
func applyBatchChange(album *entity.Album, change *entity.AlbumBatchChange) error {
	cfg, err := entity.ParseAlbumSendConfig(album.SendConfigJSON)
	if err != nil {
		return fmt.Errorf("%w: album %q has a send config that cannot be read; fix it on its own first",
			entity.ErrInvalidAlbumBatch, album.Name)
	}

	next, err := cfg.ApplyPatch(change.Config)
	if err != nil {
		return err
	}

	album.SendConfigJSON = next.JSON()

	if change.SendMode != "" {
		album.SendMode = change.SendMode
	}

	if change.Display != nil {
		album.Display = *change.Display
	}

	if change.Attributes != nil {
		attrs, merr := entity.MergeAlbumAttributes(album.Attributes, change.Attributes)
		if merr != nil {
			return fmt.Errorf("%w: album %q: %w", entity.ErrInvalidAlbumBatch, album.Name, merr)
		}

		album.Attributes = attrs
	}

	return nil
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
