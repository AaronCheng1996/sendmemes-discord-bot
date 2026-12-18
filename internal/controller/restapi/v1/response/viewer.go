package response

import (
	"encoding/json"
	"time"
)

// ViewerAlbum is an album card in sendmemes-web. It carries browsing
// fields only; nothing here reveals how or where the album is delivered.
type ViewerAlbum struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
	// Path is the folder path from the synced root, for grouping and display.
	Path string `json:"path,omitempty"`
	// Mode is the album's send mode. Viewers older than Display read "Order"
	// as "this is a comic"; current ones go by Display.
	Mode string `json:"mode"`
	// Display is how to present the album, already resolved: "grid",
	// "reader", or a plugin's renderer id. Auto never reaches the viewer, so a
	// viewer without the named renderer falls back to grid, or to reader
	// when Mode is Order.
	Display string `json:"display"`
	// Attributes is the album's free-form settings for the viewer and its
	// plugins. Left out when the album has none.
	Attributes json.RawMessage `json:"attributes,omitempty"`
	MediaCount int             `json:"media_count"`
	Likes      int             `json:"likes"`
	UpdatedAt  *time.Time      `json:"updated_at,omitempty"`
	CoverURL   string          `json:"cover_url,omitempty"`
	// NSFW is always present: the site treats an album that does not say as
	// NSFW, so that a bot too old to know the field hides things rather than
	// showing them to everyone.
	NSFW bool `json:"nsfw"`
}

// ViewerMedia is one file in the viewer. Both URLs are relative to the API
// base and self-authorizing (they carry their own signature and expiry), so
// they drop straight into an <img> or <video> src.
type ViewerMedia struct {
	ID       int    `json:"id"`
	Kind     string `json:"kind"`
	Name     string `json:"name"`
	Size     int64  `json:"size,omitempty"`
	IsCover  bool   `json:"is_cover,omitempty"`
	ThumbURL string `json:"thumb_url"`
	URL      string `json:"url"`
	// AlbumID and AlbumName are set in the shuffle feed, where neighboring
	// items come from different albums.
	AlbumID   int    `json:"album_id,omitempty"`
	AlbumName string `json:"album_name,omitempty"`
}

// ViewerAlbumDetail is one album with all of its media.
type ViewerAlbumDetail struct {
	ViewerAlbum
	Media []ViewerMedia `json:"media"`
}
