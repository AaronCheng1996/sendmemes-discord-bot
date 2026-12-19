// Package viewer implements the read-only use case behind sendmemes-web.
package viewer

import (
	"context"
	"fmt"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/repo"
	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/usecase"
)

// maxFeedLimit caps one shuffle-feed page. The feed refills as it is scrolled,
// so a page only has to stay ahead of a thumb.
const maxFeedLimit = 50

// UseCase serves sendmemes-web.
type UseCase struct {
	albums   repo.AlbumsRepo
	images   repo.ImagesRepo
	imagesUC usecase.Images
	source   repo.MediaSource
	signer   *Signer
	files    repo.AlbumFilesRepo
}

// SetAlbumFiles has albums carry their sidecar files. Until it is called an
// album has none.
func (uc *UseCase) SetAlbumFiles(f repo.AlbumFilesRepo) { uc.files = f }

// New creates the viewer use case. signer authorizes the media URLs it hands
// out; see NewSigner.
func New(albums repo.AlbumsRepo, images repo.ImagesRepo, imagesUC usecase.Images, source repo.MediaSource, signer *Signer) *UseCase {
	return &UseCase{albums: albums, images: images, imagesUC: imagesUC, source: source, signer: signer}
}

// ListAlbums returns a page of browsable albums, each with the image its card
// should show.
func (uc *UseCase) ListAlbums(ctx context.Context, q entity.ViewerAlbumQuery, offset, limit int) ([]entity.ViewerAlbum, int, error) {
	aq := toAdminQuery(q)

	albums, err := uc.albums.List(ctx, aq, offset, limit)
	if err != nil {
		return nil, 0, fmt.Errorf("ViewerUseCase - ListAlbums - albums.List: %w", err)
	}
	total, err := uc.albums.Count(ctx, aq)
	if err != nil {
		return nil, 0, fmt.Errorf("ViewerUseCase - ListAlbums - albums.Count: %w", err)
	}

	out := make([]entity.ViewerAlbum, 0, len(albums))
	for i := range albums {
		out = append(out, entity.ViewerAlbum{Album: albums[i], CoverImageID: uc.coverImageID(ctx, &albums[i])})
	}

	return out, total, nil
}

// toAdminQuery maps the viewer's small vocabulary onto the admin list query,
// which already knows how to sort by the computed media_count / updated_at.
func toAdminQuery(q entity.ViewerAlbumQuery) repo.AlbumAdminListQuery {
	aq := repo.AlbumAdminListQuery{IDs: q.IDs}
	switch q.Sort {
	case entity.ViewerSortPopular:
		aq.SortBy = "positive_rating"
	case entity.ViewerSortName:
		aq.SortBy, aq.SortAsc = "name", true
	case entity.ViewerSortSize:
		aq.SortBy = "media_count"
	default:
		aq.SortBy = "updated"
	}
	if q.Search != "" {
		aq.FilterCol, aq.FilterQ = "name", q.Search
	}
	return aq
}

// coverImageID mirrors the admin dashboard's preview choice: the explicit
// cover, else the album's lowest-id still. One query per album without a
// cover — acceptable at a page size of a few dozen, and the first thing to
// fold into the list query if it ever shows up in a profile.
//
// It is best-effort and returns 0 on any failure: a lookup that fails costs
// the card its picture, not the page.
func (uc *UseCase) coverImageID(ctx context.Context, a *entity.Album) int {
	if a.HasCover && a.CoverImageID > 0 {
		return a.CoverImageID
	}

	img, found, err := uc.images.GetFirstByAlbum(ctx, a.ID)
	if err != nil || !found {
		return 0
	}

	return img.ID
}

// GetAlbum returns a browsable album and its media in reading order.
func (uc *UseCase) GetAlbum(ctx context.Context, id int) (entity.ViewerAlbum, []entity.Image, error) {
	a, err := uc.albums.GetByID(ctx, id)
	if err != nil || a.MissingSince != nil {
		return entity.ViewerAlbum{}, nil, entity.ErrViewerNotFound
	}

	media, err := uc.imagesUC.GetComicPages(ctx, a)
	if err != nil {
		return entity.ViewerAlbum{}, nil, fmt.Errorf("ViewerUseCase - GetAlbum - GetComicPages: %w", err)
	}

	a.MediaCount = len(media)

	var files []entity.AlbumFile
	if uc.files != nil {
		if files, err = uc.files.ListByAlbum(ctx, a.ID, false); err != nil {
			return entity.ViewerAlbum{}, nil, fmt.Errorf("ViewerUseCase - GetAlbum - files.ListByAlbum: %w", err)
		}
	}

	return entity.ViewerAlbum{Album: a, CoverImageID: uc.coverImageID(ctx, &a), Files: files}, media, nil
}

// AlbumFile returns one of a browsable album's sidecar files.
func (uc *UseCase) AlbumFile(ctx context.Context, albumID int, name string) (entity.AlbumFile, error) {
	_, f, err := uc.albumFile(ctx, albumID, name)

	return f, err
}

// OpenAlbumFile streams one of a browsable album's sidecar files from the
// media source. The text AlbumFile returns is kept only for small UTF-8
// files; this reads any of them, a range at a time when byteRange asks.
func (uc *UseCase) OpenAlbumFile(ctx context.Context, albumID int, name, byteRange string) (repo.MediaStream, error) {
	a, f, err := uc.albumFile(ctx, albumID, name)
	if err != nil {
		return repo.MediaStream{}, err
	}

	if !entity.IsManagedMediaSource(f.Source) {
		return repo.MediaStream{}, entity.ErrViewerNotFound
	}

	// The sync reads a sidecar file through OpenMedia the same way.
	stream, err := uc.source.OpenMedia(ctx, entity.Image{
		FileID:    f.FileID,
		URL:       f.Name,
		Source:    f.Source,
		AlbumID:   a.ID,
		AlbumName: a.Name,
	}, entity.MediaVariantOriginal, byteRange)
	if err != nil {
		return repo.MediaStream{}, fmt.Errorf("ViewerUseCase - OpenAlbumFile - album %d, %q: %w", albumID, name, err)
	}

	return stream, nil
}

// albumFile finds a live sidecar file of an album that is not missing.
func (uc *UseCase) albumFile(ctx context.Context, albumID int, name string) (entity.Album, entity.AlbumFile, error) {
	a, err := uc.albums.GetByID(ctx, albumID)
	if err != nil || a.MissingSince != nil || uc.files == nil {
		return entity.Album{}, entity.AlbumFile{}, entity.ErrViewerNotFound
	}

	f, found, err := uc.files.Get(ctx, albumID, name)
	if err != nil {
		return entity.Album{}, entity.AlbumFile{}, fmt.Errorf("ViewerUseCase - AlbumFile - files.Get: %w", err)
	}

	if !found {
		return entity.Album{}, entity.AlbumFile{}, entity.ErrViewerNotFound
	}

	return a, f, nil
}

// RandomAlbum picks a random album from the whole library.
func (uc *UseCase) RandomAlbum(ctx context.Context) (entity.Album, error) {
	a, err := uc.albums.GetRandom(ctx, entity.AlbumPathFilter{})
	if err != nil {
		return entity.Album{}, entity.ErrViewerNotFound
	}
	return a, nil
}

// Feed returns random files from across the library.
func (uc *UseCase) Feed(ctx context.Context, limit int) ([]entity.Image, error) {
	limit = max(1, min(limit, maxFeedLimit))

	items, err := uc.images.ListRandom(ctx, limit)
	if err != nil {
		return nil, fmt.Errorf("ViewerUseCase - Feed - ListRandom: %w", err)
	}
	return items, nil
}

// LikeAlbum bumps the album's rating. Repeat taps are the client's concern:
// the counter is a popularity signal, not a ledger of who liked what.
func (uc *UseCase) LikeAlbum(ctx context.Context, id int) error {
	a, err := uc.albums.GetByID(ctx, id)
	if err != nil || a.MissingSince != nil {
		return entity.ErrViewerNotFound
	}
	if err := uc.imagesUC.IncrAlbumRating(ctx, id); err != nil {
		return fmt.Errorf("ViewerUseCase - LikeAlbum - IncrAlbumRating: %w", err)
	}
	return nil
}

// SignMedia authorizes one media URL.
func (uc *UseCase) SignMedia(imageID int, variant entity.MediaVariant) (exp int64, sig string) {
	return uc.signer.Sign(imageID, variant)
}

// VerifyMedia checks a media URL's signature and expiry.
func (uc *UseCase) VerifyMedia(imageID int, variant entity.MediaVariant, exp int64, sig string) bool {
	return uc.signer.Verify(imageID, variant, exp, sig)
}

// OpenMedia streams one live, source-backed file. Manually created rows carry
// a literal URL rather than a file the source can open, so they are not
// streamable and read as not found.
func (uc *UseCase) OpenMedia(ctx context.Context, imageID int, variant entity.MediaVariant, byteRange string) (repo.MediaStream, error) {
	img, err := uc.images.GetByID(ctx, imageID)
	if err != nil || img.DeletedAt != nil || !entity.IsManagedMediaSource(img.Source) {
		return repo.MediaStream{}, entity.ErrViewerNotFound
	}
	stream, err := uc.source.OpenMedia(ctx, img, variant, byteRange)
	if err != nil {
		return repo.MediaStream{}, fmt.Errorf("ViewerUseCase - OpenMedia - image %d: %w", imageID, err)
	}
	return stream, nil
}
