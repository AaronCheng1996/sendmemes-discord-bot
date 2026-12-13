// Package imagetext makes the library searchable by the words in its pictures.
//
// The reading itself happens elsewhere: an OCR sidecar asks for the pictures
// still to read, downloads each one through this server and reports the text
// back, all over the ingest API. This package hands out that work, stores the
// results, and answers searches from the viewer and the dashboard.
package imagetext

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/repo"
)

const (
	// maxPending caps one batch handed to the reader.
	maxPending = 500
	// maxSearchResults caps one page of search results.
	maxSearchResults = 200
	// maxHitText is how much of a match's text a search result carries: a
	// caption is short, and a screenshot full of text needs no more to be
	// recognized.
	maxHitText = 300
	// maxEditedText caps text a person types.
	maxEditedText = 20000
)

// UseCase reads and writes the text found in pictures.
type UseCase struct {
	texts  repo.ImageTextsRepo
	images repo.ImagesRepo
	source repo.MediaSource
	runs   repo.TaskRunsRepo
	audit  repo.AdminAuditRepo
}

// New creates the use case.
func New(
	texts repo.ImageTextsRepo, images repo.ImagesRepo, source repo.MediaSource,
	runs repo.TaskRunsRepo, audit repo.AdminAuditRepo,
) *UseCase {
	return &UseCase{texts: texts, images: images, source: source, runs: runs, audit: audit}
}

// readable returns the image when the reader may work on it: a live picture
// from a managed media source.
func (uc *UseCase) readable(ctx context.Context, imageID int) (entity.Image, error) {
	img, err := uc.images.GetByID(ctx, imageID)
	if err != nil || img.DeletedAt != nil || img.Kind != entity.MediaKindImage || !entity.IsManagedMediaSource(img.Source) {
		return entity.Image{}, entity.ErrImageTextNotFound
	}

	return img, nil
}

// Pending returns the next pictures to read and how many wait in all.
func (uc *UseCase) Pending(ctx context.Context, limit int) ([]entity.PendingImageText, int, error) {
	limit = min(max(limit, 1), maxPending)

	items, total, err := uc.texts.Pending(ctx, limit)
	if err != nil {
		return nil, 0, fmt.Errorf("ImageTextUseCase - Pending: %w", err)
	}

	if items == nil {
		items = []entity.PendingImageText{}
	}

	return items, total, nil
}

// OpenMedia streams a picture's original for the reader. The original, not a
// thumbnail: pCloud's thumbnails stop at a size that leaves the text of a long
// screenshot unreadable, and the reader scales down on its own side.
func (uc *UseCase) OpenMedia(ctx context.Context, imageID int) (repo.MediaStream, error) {
	img, err := uc.readable(ctx, imageID)
	if err != nil {
		return repo.MediaStream{}, err
	}

	stream, err := uc.source.OpenMedia(ctx, img, entity.MediaVariantOriginal, "")
	if err != nil {
		return repo.MediaStream{}, fmt.Errorf("ImageTextUseCase - OpenMedia - image %d: %w", imageID, err)
	}

	return stream, nil
}

// Save stores what the reader found. saved is false when a person has
// corrected the picture's text, which the reader never overwrites.
func (uc *UseCase) Save(ctx context.Context, imageID int, t *entity.ImageText) (bool, error) {
	if _, err := uc.readable(ctx, imageID); err != nil {
		return false, err
	}

	t.ImageID = imageID
	if err := t.Normalize(); err != nil {
		return false, err
	}

	saved, err := uc.texts.Save(ctx, t)
	if err != nil {
		return false, fmt.Errorf("ImageTextUseCase - Save: %w", err)
	}

	return saved, nil
}

// Status reports how far the reader has got, with its latest run.
func (uc *UseCase) Status(ctx context.Context) (entity.ImageTextStatus, error) {
	status, err := uc.texts.Status(ctx)
	if err != nil {
		return entity.ImageTextStatus{}, fmt.Errorf("ImageTextUseCase - Status: %w", err)
	}

	runs, err := uc.runs.List(ctx, repo.TaskRunListQuery{Source: entity.TaskRunSourceImageText}, 0, 1)
	if err != nil {
		return entity.ImageTextStatus{}, fmt.Errorf("ImageTextUseCase - Status - runs: %w", err)
	}

	if len(runs) > 0 {
		status.LastRun = &runs[0]
	}

	return status, nil
}

// Reset has the reader go over pictures again: the failed ones, or everything
// nobody corrected by hand.
func (uc *UseCase) Reset(ctx context.Context, actor string, failedOnly bool) (int64, error) {
	n, err := uc.texts.Reset(ctx, failedOnly)
	if err != nil {
		return 0, fmt.Errorf("ImageTextUseCase - Reset: %w", err)
	}

	scope := "all"
	if failedOnly {
		scope = "failed"
	}

	uc.record(ctx, actor, "image_text.reset", "", map[string]any{"scope": scope, "rows": n})

	return n, nil
}

// maxResetImages bounds one "read these again" request from the dashboard.
const maxResetImages = 500

// ResetImages has the reader go over the given pictures again: the Images
// page's batch action. Text a person corrected is kept.
func (uc *UseCase) ResetImages(ctx context.Context, actor string, imageIDs []int) (int64, error) {
	if len(imageIDs) == 0 || len(imageIDs) > maxResetImages {
		return 0, fmt.Errorf("%w: select 1 to %d pictures", entity.ErrInvalidImageText, maxResetImages)
	}

	n, err := uc.texts.ResetImages(ctx, imageIDs)
	if err != nil {
		return 0, fmt.Errorf("ImageTextUseCase - ResetImages: %w", err)
	}

	uc.record(ctx, actor, "image_text.reset", "", map[string]any{"scope": "selected", "image_ids": imageIDs, "rows": n})

	return n, nil
}

// Get returns one picture's text.
func (uc *UseCase) Get(ctx context.Context, imageID int) (entity.ImageText, error) {
	t, err := uc.texts.Get(ctx, imageID)
	if err != nil {
		return entity.ImageText{}, fmt.Errorf("ImageTextUseCase - Get: %w", err)
	}

	return t, nil
}

// Correct replaces a picture's text with what a person typed. The row is
// marked edited, so the reader leaves it alone from then on.
func (uc *UseCase) Correct(ctx context.Context, actor string, imageID int, text string) (entity.ImageText, error) {
	img, err := uc.images.GetByID(ctx, imageID)
	if err != nil || img.DeletedAt != nil || img.Kind != entity.MediaKindImage {
		return entity.ImageText{}, entity.ErrImageTextNotFound
	}

	text = strings.TrimSpace(text)
	if len(text) > maxEditedText {
		return entity.ImageText{}, fmt.Errorf("%w: text longer than %d bytes", entity.ErrInvalidImageText, maxEditedText)
	}

	out, err := uc.texts.SaveEdited(ctx, imageID, text)
	if err != nil {
		return entity.ImageText{}, fmt.Errorf("ImageTextUseCase - Correct: %w", err)
	}

	uc.record(ctx, actor, "image_text.edit", strconv.Itoa(imageID), map[string]any{"length": utf8.RuneCountInString(text)})

	return out, nil
}

// Search finds pictures whose text contains query, newest first. The query
// is normalised the way stored text is, so spacing and case never matter.
func (uc *UseCase) Search(ctx context.Context, query string, offset, limit int) ([]entity.ImageTextHit, int, error) {
	normalized := entity.NormalizeSearchText(query)
	if normalized == "" {
		return []entity.ImageTextHit{}, 0, nil
	}

	limit = min(max(limit, 1), maxSearchResults)

	hits, total, err := uc.texts.Search(ctx, normalized, max(offset, 0), limit)
	if err != nil {
		return nil, 0, fmt.Errorf("ImageTextUseCase - Search: %w", err)
	}

	if hits == nil {
		hits = []entity.ImageTextHit{}
	}

	for i := range hits {
		hits[i].Text = clip(hits[i].Text, maxHitText)
	}

	return hits, total, nil
}

// clip shortens s to at most n runes, marking the cut.
func clip(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}

	return string([]rune(s)[:n]) + "…"
}

// record writes an audit entry. A failed write must not fail the action it
// describes, so the error is dropped, as everywhere else that audits.
func (uc *UseCase) record(ctx context.Context, actor, action, targetID string, metadata map[string]any) {
	if uc.audit == nil {
		return
	}

	if actor == "" {
		actor = "api_key"
	}

	_ = uc.audit.Insert(ctx, entity.AdminAuditLog{ //nolint:errcheck // an audit failure must not fail the action it records
		Actor:      actor,
		Action:     action,
		TargetType: "image_text",
		TargetID:   targetID,
		Metadata:   metadata,
	})
}
