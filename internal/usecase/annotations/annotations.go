// Package annotations hands files to annotation workers and keeps what they
// find: tags, an NSFW score, the characters in a picture, a translation. It
// is the OCR flow made general. A worker asks for the files of its kind
// still to do, downloads each through this server, and reports a JSON result
// back; the bot stores it, makes its text searchable, and hands it to the
// viewer and its plugins. It never reads the result itself.
package annotations

import (
	"context"
	"fmt"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/repo"
)

// maxPending caps one batch handed to a worker.
const maxPending = 500

// UseCase hands out annotation work and keeps the results.
type UseCase struct {
	annotations repo.AnnotationsRepo
	images      repo.ImagesRepo
	source      repo.MediaSource
	audit       repo.AdminAuditRepo
}

// New creates the use case.
func New(annotations repo.AnnotationsRepo, images repo.ImagesRepo, source repo.MediaSource, audit repo.AdminAuditRepo) *UseCase {
	return &UseCase{annotations: annotations, images: images, source: source, audit: audit}
}

// mediaKinds reads a worker's choice of media: "image" (the default),
// "video", or "all".
func mediaKinds(s string) ([]string, error) {
	switch s {
	case "", entity.MediaKindImage:
		return []string{entity.MediaKindImage}, nil
	case entity.MediaKindVideo:
		return []string{entity.MediaKindVideo}, nil
	case "all":
		return []string{entity.MediaKindImage, entity.MediaKindVideo}, nil
	}

	return nil, fmt.Errorf("%w: media %q (want image, video or all)", entity.ErrInvalidAnnotation, s)
}

// workable returns the file when a worker may annotate it: live, and from a
// source the bot can read.
func (uc *UseCase) workable(ctx context.Context, imageID int) (entity.Image, error) {
	img, err := uc.images.GetByID(ctx, imageID)
	if err != nil || img.DeletedAt != nil || !entity.IsManagedMediaSource(img.Source) {
		return entity.Image{}, entity.ErrAnnotationNotFound
	}

	return img, nil
}

// Pending returns the next files of the chosen media for a worker of kind,
// and how many wait in all.
func (uc *UseCase) Pending(ctx context.Context, kind, media string, limit int) ([]entity.PendingAnnotation, int, error) {
	kind, err := entity.ParseAnnotationKind(kind)
	if err != nil {
		return nil, 0, err
	}

	kinds, err := mediaKinds(media)
	if err != nil {
		return nil, 0, err
	}

	items, total, err := uc.annotations.Pending(ctx, kind, kinds, min(max(limit, 1), maxPending))
	if err != nil {
		return nil, 0, fmt.Errorf("AnnotationsUseCase - Pending: %w", err)
	}

	return items, total, nil
}

// OpenMedia streams a file's original for a worker.
func (uc *UseCase) OpenMedia(ctx context.Context, imageID int) (repo.MediaStream, error) {
	img, err := uc.workable(ctx, imageID)
	if err != nil {
		return repo.MediaStream{}, err
	}

	stream, err := uc.source.OpenMedia(ctx, img, entity.MediaVariantOriginal, "")
	if err != nil {
		return repo.MediaStream{}, fmt.Errorf("AnnotationsUseCase - OpenMedia - image %d: %w", imageID, err)
	}

	return stream, nil
}

// Save stores a worker's result for one file.
func (uc *UseCase) Save(ctx context.Context, imageID int, a *entity.Annotation) error {
	if _, err := uc.workable(ctx, imageID); err != nil {
		return err
	}

	a.ImageID = imageID
	if err := a.Normalize(); err != nil {
		return err
	}

	if err := uc.annotations.Save(ctx, a); err != nil {
		return fmt.Errorf("AnnotationsUseCase - Save: %w", err)
	}

	return nil
}

// Kinds reports how far each kind of annotation has got.
func (uc *UseCase) Kinds(ctx context.Context) ([]entity.AnnotationKindStatus, error) {
	out, err := uc.annotations.Kinds(ctx)
	if err != nil {
		return nil, fmt.Errorf("AnnotationsUseCase - Kinds: %w", err)
	}

	return out, nil
}

// ForImage returns every annotation of one file.
func (uc *UseCase) ForImage(ctx context.Context, imageID int) ([]entity.Annotation, error) {
	out, err := uc.annotations.ListByImage(ctx, imageID)
	if err != nil {
		return nil, fmt.Errorf("AnnotationsUseCase - ForImage: %w", err)
	}

	return out, nil
}

// ForAlbum returns the done annotations of kind on an album's files; every
// kind when kind is empty.
func (uc *UseCase) ForAlbum(ctx context.Context, albumID int, kind string) ([]entity.Annotation, error) {
	if kind != "" {
		var err error
		if kind, err = entity.ParseAnnotationKind(kind); err != nil {
			return nil, err
		}
	}

	out, err := uc.annotations.ListByAlbum(ctx, albumID, kind)
	if err != nil {
		return nil, fmt.Errorf("AnnotationsUseCase - ForAlbum: %w", err)
	}

	return out, nil
}

// Reset has the workers of kind go over its failed files again, or every
// file.
func (uc *UseCase) Reset(ctx context.Context, actor, kind string, failedOnly bool) (int64, error) {
	kind, err := entity.ParseAnnotationKind(kind)
	if err != nil {
		return 0, err
	}

	n, err := uc.annotations.Reset(ctx, kind, failedOnly)
	if err != nil {
		return 0, fmt.Errorf("AnnotationsUseCase - Reset: %w", err)
	}

	scope := "all"
	if failedOnly {
		scope = "failed"
	}

	if uc.audit != nil {
		if actor == "" {
			actor = "api_key"
		}

		_ = uc.audit.Insert(ctx, entity.AdminAuditLog{ //nolint:errcheck // an audit failure must not fail the action it records
			Actor: actor, Action: "annotations.reset", TargetType: "annotations", TargetID: kind,
			Metadata: map[string]any{"scope": scope, "rows": n},
		})
	}

	return n, nil
}
