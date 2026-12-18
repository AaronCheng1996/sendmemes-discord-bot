package entity

import (
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"strings"
	"time"
)

// MediaKindFile marks a listed file that is neither a picture nor a video. A
// sync keeps the ones the sidecar_files option names, and ignores the rest.
const MediaKindFile = "file"

// AlbumManifestName is the sidecar file a sync applies to its album.
const AlbumManifestName = "album.json"

// MaxAlbumFileBytes is the largest sidecar file whose content is kept. A
// larger one is still listed, without content.
const MaxAlbumFileBytes = 64 << 10

// DefaultSidecarFiles is what the sidecar_files option means when unset.
func DefaultSidecarFiles() []string { return []string{AlbumManifestName} }

// AlbumFile is a sidecar file: one a sync carries along with an album.
type AlbumFile struct {
	ID      int64  `json:"id"`
	AlbumID int    `json:"album_id"`
	Source  string `json:"-"`
	FileID  int64  `json:"-"`
	Name    string `json:"name"`
	Size    int64  `json:"size"`
	// Version is the source's tag for this version of the file.
	Version string `json:"-"`
	// Content is the file's text; nil when it is too large, not UTF-8, or
	// could not be read (Error says which).
	Content *string `json:"-"`
	// Error says what went wrong with the file: why there is no content, or
	// why an album.json that has some could not be applied.
	Error     string     `json:"error,omitempty"`
	UpdatedAt time.Time  `json:"updated_at"`
	DeletedAt *time.Time `json:"deleted_at,omitempty"`
}

// HasContent reports whether the file's text is kept.
func (f *AlbumFile) HasContent() bool { return f.Content != nil }

// MatchesSidecar reports whether a file name matches one of the patterns:
// shell globs (*, ?, [...]) against the base name, case ignored.
func MatchesSidecar(name string, patterns []string) bool {
	base := strings.ToLower(path.Base(name))
	for _, p := range patterns {
		if ok, err := path.Match(strings.ToLower(p), base); err == nil && ok {
			return true
		}
	}

	return false
}

// ErrInvalidAlbumManifest is an album.json that cannot be applied.
var ErrInvalidAlbumManifest = errors.New("invalid album.json")

// AlbumManifest is what an album.json may set on its album. Anything else in
// the file is left for plugins, which read the file itself.
type AlbumManifest struct {
	// Display, when present, sets the album's viewer display.
	Display *AlbumDisplay
	// Attributes, when present, is merged into the album's attributes: its
	// keys replace the album's, a null removes one.
	Attributes json.RawMessage
}

// ParseAlbumManifest reads an album.json.
func ParseAlbumManifest(raw string) (AlbumManifest, error) {
	var doc struct {
		Display    *string         `json:"display"`
		Attributes json.RawMessage `json:"attributes"`
	}
	if err := json.Unmarshal([]byte(raw), &doc); err != nil {
		return AlbumManifest{}, fmt.Errorf("%w: %w", ErrInvalidAlbumManifest, err)
	}

	var m AlbumManifest

	if doc.Display != nil {
		d, err := ParseAlbumDisplay(*doc.Display)
		if err != nil {
			return AlbumManifest{}, fmt.Errorf("%w: %w", ErrInvalidAlbumManifest, err)
		}

		m.Display = &d
	}

	if len(doc.Attributes) > 0 && string(doc.Attributes) != jsonNull {
		if _, err := NormalizeAlbumAttributes(doc.Attributes); err != nil {
			return AlbumManifest{}, fmt.Errorf("%w: %w", ErrInvalidAlbumManifest, err)
		}

		m.Attributes = doc.Attributes
	}

	return m, nil
}
