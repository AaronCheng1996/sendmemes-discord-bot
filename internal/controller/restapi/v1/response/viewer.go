package response

import (
	"encoding/json"
	"time"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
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
	// FilesUpdatedAt changes whenever the album's sidecar files do; a
	// viewer that cached the album's detail fetches it again then.
	FilesUpdatedAt *time.Time `json:"files_updated_at,omitempty"`
	CoverURL       string     `json:"cover_url,omitempty"`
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
	// Files are the album's sidecar files; GET .../files/{name} reads one.
	Files []AlbumFile `json:"files"`
}

// AlbumFile is a sidecar file: one a sync carries along with its album.
type AlbumFile struct {
	Name      string    `json:"name"`
	Size      int64     `json:"size"`
	UpdatedAt time.Time `json:"updated_at"`
	// HasContent says whether the file's text is kept and can be read.
	HasContent bool `json:"has_content"`
	// Error says why there is no content, or why an album.json was not
	// applied.
	Error string `json:"error,omitempty"`
	// Content is the file's text, on the dashboard's list only.
	Content *string `json:"content,omitempty"`
}

// NewAlbumFile describes f, leaving its content out unless withContent.
func NewAlbumFile(f *entity.AlbumFile, withContent bool) AlbumFile {
	out := AlbumFile{Name: f.Name, Size: f.Size, UpdatedAt: f.UpdatedAt, HasContent: f.HasContent(), Error: f.Error}
	if withContent {
		out.Content = f.Content
	}

	return out
}
