// Downloading album media into memory as fileEntry values, optionally
// narrowed to one message worth with fitToLimit.

package discord

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
)

// downloadPool fetches all images from pCloud into memory as fileEntry values.
// Failed individual downloads are skipped and logged.
func (b *Bot) downloadPool(ctx context.Context, imgs []entity.Image) ([]fileEntry, error) {
	entries := make([]fileEntry, 0, len(imgs))
	for _, img := range imgs {
		u, err := b.imagesUC.ResolveURL(ctx, img)
		if err != nil {
			b.l.Error(fmt.Errorf("downloadPool ResolveURL id=%d: %w", img.ID, err))
			continue
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			b.l.Error(fmt.Errorf("downloadPool NewRequest id=%d: %w", img.ID, err))
			continue
		}
		resp, err := b.httpClient.Do(req)
		if err != nil {
			b.l.Error(fmt.Errorf("downloadPool Do id=%d: %w", img.ID, err))
			continue
		}
		data, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			b.l.Error(fmt.Errorf("downloadPool ReadAll id=%d: %w", img.ID, err))
			continue
		}
		name := img.URL
		if name == "" {
			name = fmt.Sprintf("image_%d.jpg", img.ID)
		}
		entries = append(entries, fileEntry{
			data:    data,
			name:    name,
			isCover: img.IsCover,
		})
	}
	if len(entries) == 0 {
		return nil, fmt.Errorf("downloadPool: all %d images failed to download", len(imgs))
	}
	return entries, nil
}

// errNothingFits reports that every downloaded image was individually larger
// than the message budget. It is a different problem from a download that
// failed, and the operator fixes it differently, so the two are not merged.
var errNothingFits = errors.New("no image fits within the upload budget")

// downloadAndFit downloads imgs as a pool, then applies fitToLimit to produce
// at most albumBatchSize files that fit channelID's upload budget.
func (b *Bot) downloadAndFit(ctx context.Context, channelID string, imgs []entity.Image) ([]fileEntry, error) {
	return b.downloadAndFitN(ctx, channelID, imgs, albumBatchSize)
}

// downloadAndFitN is downloadAndFit with a caller-chosen target count, used by
// delivery paths whose per-album send config overrides the batch size.
func (b *Bot) downloadAndFitN(ctx context.Context, channelID string, imgs []entity.Image, targetCount int) ([]fileEntry, error) {
	pool, err := b.downloadPool(ctx, imgs)
	if err != nil {
		return nil, err
	}
	selected := fitToLimit(b.l, pool, targetCount, b.uploadLimit(channelID))
	if len(selected) == 0 {
		return nil, errNothingFits
	}
	return selected, nil
}
