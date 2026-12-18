package entity

import (
	"errors"
	"fmt"
	"strings"
)

// ErrViewerNotFound is what the viewer answers for anything it will not show:
// an unknown id, a soft-deleted file, an album whose folder went missing. One
// error for all of them, so a probe cannot tell "gone" from "never existed".
var ErrViewerNotFound = errors.New("not found")

// MediaVariant selects which rendition of a file the viewer's media proxy
// streams. A grid of forty thumbnails must not cost forty full-size downloads,
// so the two are separate requests with separate signatures.
type MediaVariant string

const (
	// MediaVariantOriginal is the file itself: what the lightbox shows, and the
	// only variant a video can play from or a GIF can animate in.
	MediaVariantOriginal MediaVariant = "original"
	// MediaVariantThumb is a downscaled still where the source can make one
	// (pCloud renders it server-side), and the original where it cannot.
	MediaVariantThumb MediaVariant = "thumb"
)

// ParseMediaVariant validates a variant from a URL path segment.
func ParseMediaVariant(s string) (MediaVariant, error) {
	switch v := MediaVariant(strings.ToLower(strings.TrimSpace(s))); v {
	case MediaVariantOriginal, MediaVariantThumb:
		return v, nil
	default:
		return "", fmt.Errorf("invalid media variant: %q", s)
	}
}

// ViewerAlbum is an album as sendmemes-web sees it: the browsing fields
// only, with none of the delivery configuration (send config, folder ids,
// public links) that the admin surface exposes.
type ViewerAlbum struct {
	Album Album
	// CoverImageID is the image the album card shows: the explicit cover when
	// there is one, else the album's first still. 0 when it has no still at all.
	CoverImageID int
	// Files are the album's sidecar files, filled in for one album only.
	Files []AlbumFile
}

// Viewer album sort orders. Recent is the default because "what is new" is
// the question a phone is usually opened to answer.
const (
	ViewerSortRecent  = "recent"
	ViewerSortPopular = "popular"
	ViewerSortName    = "name"
	ViewerSortSize    = "size"
)

// ViewerAlbumQuery narrows the viewer's album listing.
type ViewerAlbumQuery struct {
	Sort   string // one of the ViewerSort* values; anything else means recent
	Search string // case-insensitive substring of the album name
	IDs    []int  // when non-empty, only these albums (a device's favorites)
}
