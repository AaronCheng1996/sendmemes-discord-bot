package entity

import (
	"path/filepath"
	"slices"
	"strings"
)

// Media source labels recorded on Image.Source, identifying which configured
// MediaSource resolved and owns the image's file. ImagesUseCase resolves URLs
// through a MediaSource only for the labels in ManagedMediaSources; images with
// any other Source (e.g. manually created via the admin API with a literal URL)
// are treated as already-resolved plain URLs.
const (
	MediaSourcePCloud = "pcloud"
	MediaSourceLocal  = "local"
	MediaSourceHTTP   = "http"
)

// ManagedMediaSources lists every label a MediaSource stamps on the images it
// syncs. The registry in internal/repo/mediasource holds one source per label,
// and its test fails if a source is missing here.
func ManagedMediaSources() []string {
	return []string{MediaSourcePCloud, MediaSourceLocal, MediaSourceHTTP}
}

// MediaType is one recognized file extension: what kind of media it is and the
// MIME type the viewer's media proxy serves it as.
type MediaType struct {
	Kind        string // MediaKindImage or MediaKindVideo
	ContentType string
}

// mediaTypes maps a lowercased file extension to its MediaType. Extensions
// absent from the map are not recognized as media by any MediaSource. The MIME
// types are spelled out rather than taken from the mime package because the
// release image is built FROM scratch, where there is no /etc/mime.types and
// Go's built-in table has no video types.
var mediaTypes = map[string]MediaType{ //nolint:gochecknoglobals // a read-only lookup table
	".jpg":  {MediaKindImage, "image/jpeg"},
	".jpeg": {MediaKindImage, "image/jpeg"},
	".png":  {MediaKindImage, "image/png"},
	".gif":  {MediaKindImage, "image/gif"},
	".webp": {MediaKindImage, "image/webp"},
	".mp4":  {MediaKindVideo, "video/mp4"},
	".webm": {MediaKindVideo, "video/webm"},
	".mov":  {MediaKindVideo, "video/quicktime"},
	".m4v":  {MediaKindVideo, "video/x-m4v"},
	".mkv":  {MediaKindVideo, "video/x-matroska"},
	".avi":  {MediaKindVideo, "video/x-msvideo"},
}

// MediaTypeOf returns the MediaType for name's extension and whether the
// extension is recognized as media.
func MediaTypeOf(name string) (MediaType, bool) {
	t, ok := mediaTypes[strings.ToLower(filepath.Ext(name))]

	return t, ok
}

// ContentTypeOf returns the MIME type for name's extension, or
// application/octet-stream for one that is not a recognized media extension.
func ContentTypeOf(name string) string {
	if t, ok := MediaTypeOf(name); ok {
		return t.ContentType
	}

	return "application/octet-stream"
}

// KindOfExtension returns the media kind for name's file extension and
// whether the extension is recognized as media.
func KindOfExtension(name string) (string, bool) {
	t, ok := MediaTypeOf(name)

	return t.Kind, ok
}

// IsManagedMediaSource reports whether source is a MediaSource-backed image
// (as opposed to a manually created one with a literal/absolute URL).
func IsManagedMediaSource(source string) bool {
	return slices.Contains(ManagedMediaSources(), source)
}
