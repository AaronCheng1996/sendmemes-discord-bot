// Package repo implements application outer layer logic. Each logic group in own file.
package repo

import (
	"context"
	"io"
	"time"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
)

//go:generate mockgen -source=contracts.go -destination=../usecase/mocks_repo_test.go -package=usecase_test

// MediaEntry is a single media file (image or video) discovered by a MediaSource.
type MediaEntry struct {
	FileID           int64
	Name             string
	ParentFolderName string // immediate parent folder name (= album name)
	ParentFolderID   int64  // source's own id for that folder; 0 when it has none
	ParentPath       string // that folder's path from the walked root, root name included
	Kind             string // "image", "video", or "file" for anything else (see entity.MediaKind*)
	Size             int64  // file size in bytes (0 when unknown)
	// Version changes whenever the file's content does, as far as the source
	// can tell without reading it; "" when it cannot.
	Version string
}

// DiscoveredFolder identifies one folder a sync run walked.
type DiscoveredFolder struct {
	// ID is the source's own folder identifier; 0 when the source has none.
	ID int64
	// Name is the leaf folder name, which is the album's name.
	Name string
	// Path is the folder's full path from the walked root, root name included.
	Path string
}

// AlbumResolution reports how ResolveByFolder matched a discovered folder to an
// album row, so the sync can record the right activity event.
type AlbumResolution struct {
	// Created is true when no album matched and a new row was inserted.
	Created bool
	// RenamedFrom holds the album's previous name when the folder was matched
	// on its id and the row was renamed to follow it. Empty otherwise.
	RenamedFrom string
}

// MediaStream is an open media body plus the response metadata a proxy needs
// to relay it faithfully. The caller owns Body and must close it.
type MediaStream struct {
	Body io.ReadCloser
	// ContentType is the MIME type to serve the bytes as.
	ContentType string
	// ContentLength is the byte count Body will yield, or -1 when unknown.
	ContentLength int64
	// Partial is true when Body holds only the requested range (an HTTP 206),
	// in which case ContentRange carries the "bytes a-b/total" header value.
	Partial      bool
	ContentRange string
	// Ranged reports whether the source honors byte ranges for this file at
	// all, i.e. whether the proxy may advertise Accept-Ranges. A video element
	// will not seek without it.
	Ranged bool
}

type (
	// AlbumsRepo manages album persistence.
	AlbumsRepo interface {
		List(ctx context.Context, q AlbumAdminListQuery, offset, limit int) ([]entity.Album, error)
		Count(ctx context.Context, q AlbumAdminListQuery) (int, error)
		GetByID(ctx context.Context, id int) (entity.Album, error)
		// Create inserts an album. A nil Display or Attributes takes the
		// column default.
		Create(ctx context.Context, e entity.AlbumEdit) (entity.Album, error)
		// ResolveByFolder maps a folder discovered by a sync run to its album
		// row, creating one with defaultMode as its send_mode when nothing
		// matches. The folder NAME is the album's identity and wins first: a row
		// already called folder.Name is the album, and folder.ID is (re)bound to
		// it. Only when no row carries the name does folder.ID take over, and the
		// row holding it is renamed in place so its rating, send mode and config
		// follow the folder. A folder.ID of 0 means the source has no folder ids;
		// resolution then falls back to name-only, as it was before. The walked
		// path is recorded on the album either way, for the rule path filters.
		ResolveByFolder(ctx context.Context, folder DiscoveredFolder, defaultMode entity.AlbumSendMode) (entity.Album, AlbumResolution, error)
		GetByName(ctx context.Context, name string) (entity.Album, error)
		// GetRandom returns a random album whose source path is in filter's
		// scope. Pass the zero filter to draw from the whole library.
		GetRandom(ctx context.Context, filter entity.AlbumPathFilter) (entity.Album, error)
		// Update writes an album's editable fields. A nil Display or
		// Attributes keeps the stored value.
		Update(ctx context.Context, id int, e entity.AlbumEdit) (entity.Album, error)
		Delete(ctx context.Context, id int) error
		// ListDrawCandidates returns every album a scheduled draw in filter's
		// scope could consider — not missing, inside the filter — with its
		// rating and live media count, ordered by id. History exclusion is
		// applied on top by entity.NewDrawPlan, not here.
		ListDrawCandidates(ctx context.Context, filter entity.AlbumPathFilter) ([]entity.DrawCandidate, error)
		// ListRecentlySent returns the limit most recently sent albums across
		// the whole library, newest first: the anti-repeat history window a
		// scheduled draw skips. A limit of 0 or less returns nothing.
		ListRecentlySent(ctx context.Context, limit int) ([]entity.RecentSend, error)
		// MarkSent stamps last_sent_at = NOW() for albumID.
		MarkSent(ctx context.Context, albumID int) error
		// IncrRating increments positive_rating by 1 for albumID.
		IncrRating(ctx context.Context, albumID int) error
		// SetCover marks an album as having a cover and records which image it is.
		SetCover(ctx context.Context, albumID, coverImageID int) error
		// ClearCover removes cover designation from an album.
		ClearCover(ctx context.Context, albumID int) error
		// MarkMissingExcept flags albums whose name was not seen in the latest
		// sync (missing_since = NOW(), already-marked albums keep their original
		// timestamp) and returns the albums it newly marked (id and name only).
		// It errors on an empty slice rather than marking everything.
		MarkMissingExcept(ctx context.Context, seenNames []string) ([]entity.Album, error)
		// ClearMissing unflags albums that reappeared in the latest sync.
		ClearMissing(ctx context.Context, seenNames []string) error
		// TopRated returns up to limit albums ordered by positive_rating DESC.
		TopRated(ctx context.Context, limit int) ([]entity.Album, error)
	}

	// ImagesRepo manages image persistence.
	ImagesRepo interface {
		List(ctx context.Context, q ImageAdminListQuery, offset, limit int) ([]entity.Image, error)
		Count(ctx context.Context, q ImageAdminListQuery) (int, error)
		GetFirstByAlbum(ctx context.Context, albumID int) (entity.Image, bool, error)
		GetByID(ctx context.Context, id int) (entity.Image, error)
		GetDefault(ctx context.Context) (entity.Image, error)
		GetRandom(ctx context.Context) (entity.Image, error)
		Insert(ctx context.Context, img entity.Image) (entity.Image, error)
		Update(ctx context.Context, img entity.Image) (entity.Image, error)
		Delete(ctx context.Context, id int) error
		// GetRandomByAlbum returns up to limit random media rows from albumID,
		// optionally excluding the row with excludeID (pass 0 for no exclusion).
		// Videos are included: Discord plays an uploaded video inline, so outside
		// Video mode a clip is just another attachment.
		GetRandomByAlbum(ctx context.Context, albumID, limit, excludeID int) ([]entity.Image, error)
		// GetAllByAlbum returns all media in albumID ordered by id, videos
		// included, optionally excluding the row with excludeID (0 = no exclusion).
		GetAllByAlbum(ctx context.Context, albumID, excludeID int) ([]entity.Image, error)
		// ListRandom returns up to limit random live files, videos included,
		// drawn across every album that is not missing — the viewer's shuffle
		// feed. Each row carries its album name.
		ListRandom(ctx context.Context, limit int) ([]entity.Image, error)
		// GetRandomVideoByAlbum returns one random video (kind='video') from albumID.
		// Returns (zero, false, nil) when the album has no videos.
		GetRandomVideoByAlbum(ctx context.Context, albumID int) (entity.Image, bool, error)
		// UpsertByFileID inserts or updates an image record keyed on file_id.
		// The bool reports whether a new row was inserted (vs. updated). A row
		// that had been soft-deleted is revived rather than re-inserted, so a
		// file that moves away and back is not announced as new content twice.
		UpsertByFileID(ctx context.Context, img entity.Image) (bool, error)
		// SoftDeleteByAlbumNotInFileIDs flags rows owned by source in albumID
		// whose file_id is not in fileIDs, scoping the prune to the syncing
		// source so a local sync never touches pCloud-sourced rows (or vice
		// versa). Already-deleted rows keep their original timestamp; the
		// returned images are the ones this call newly flagged.
		SoftDeleteByAlbumNotInFileIDs(ctx context.Context, albumID int, source string, fileIDs []int64) ([]entity.Image, error)
		// SoftDeleteByAlbum flags every live row owned by source in albumID.
		// Used when the album's whole folder disappeared, so the dashboard stops
		// listing files that cannot be fetched any more.
		SoftDeleteByAlbum(ctx context.Context, albumID int, source string) ([]entity.Image, error)
		// ReplaceFile hands the file img describes over to the row oldID,
		// which a sync has just retired because its own file is gone. The
		// row the same sync inserted for img's file is dropped, and oldID
		// takes over img's file id, name, kind and size and comes back live,
		// so everything keyed on its id (text read off the picture,
		// annotations, likes on the viewer) stays attached. Its public share
		// link is cleared: it pointed at the file that went away. It reports
		// false, changing nothing, unless img's file has a live row of its
		// own in img.AlbumID and oldID is a retired row of that album.
		ReplaceFile(ctx context.Context, oldID int, img entity.Image) (bool, error)
		// ListByAlbumAndNames returns the images in albumID whose filename is in
		// names, soft-deleted rows included — a removal event names files that
		// are, by definition, no longer live.
		ListByAlbumAndNames(ctx context.Context, albumID int, names []string) ([]entity.Image, error)
		// FindCoverByAlbum returns the image in albumID whose filename matches
		// the cover convention (ALBUM_COVER_NAMES, by default cover.* or
		// _cover.*), case-insensitive.
		FindCoverByAlbum(ctx context.Context, albumID int) (entity.Image, bool, error)
		// SetPublicLink persists the permanent pCloud public share link for image id.
		SetPublicLink(ctx context.Context, id int, link string) error
		// CountByKind returns the number of images with the given kind
		// (entity.MediaKindImage or entity.MediaKindVideo).
		CountByKind(ctx context.Context, kind string) (int, error)
		// CountAlbumMedia returns how many images and videos albumID holds.
		CountAlbumMedia(ctx context.Context, albumID int) (images, videos int, err error)
	}

	// DeliveryRulesRepo manages configurable Discord delivery rules.
	DeliveryRulesRepo interface {
		List(ctx context.Context) ([]entity.DeliveryRule, error)
		// ListActiveByTrigger returns enabled rules of the given trigger type.
		ListActiveByTrigger(ctx context.Context, triggerType string) ([]entity.DeliveryRule, error)
		GetByID(ctx context.Context, id int64) (entity.DeliveryRule, error)
		Create(ctx context.Context, rule entity.DeliveryRule) (entity.DeliveryRule, error)
		Update(ctx context.Context, rule entity.DeliveryRule) (entity.DeliveryRule, error)
		Delete(ctx context.Context, id int64) error
		Count(ctx context.Context) (int, error)
	}

	// CatalogPostsRepo remembers which forum post an album catalog keeps for
	// each album. A post is keyed by its forum and album, not by the rule.
	CatalogPostsRepo interface {
		// Get returns the post channelID keeps for albumID; found is false
		// when it has none.
		Get(ctx context.Context, channelID string, albumID int) (post entity.CatalogPost, found bool, err error)
		// GetByThread returns the post whose thread is threadID.
		GetByThread(ctx context.Context, threadID string) (post entity.CatalogPost, found bool, err error)
		// ListByAlbum returns every post any forum keeps for albumID.
		ListByAlbum(ctx context.Context, albumID int) ([]entity.CatalogPost, error)
		// Save records post, replacing whatever its forum kept for the album.
		Save(ctx context.Context, post *entity.CatalogPost) error
		// Delete forgets the post channelID keeps for albumID. Forgetting one
		// it never had is not an error.
		Delete(ctx context.Context, channelID string, albumID int) error
		// ListUnposted returns the albums in filter's scope that channelID has
		// no post for: not missing, holding at least one live file, oldest
		// first.
		ListUnposted(ctx context.Context, channelID string, filter entity.AlbumPathFilter) ([]entity.Album, error)
	}

	// RatedMessagesRepo remembers which album a scheduled post shows, so a
	// reaction on the post can rate it.
	RatedMessagesRepo interface {
		// Track records that messageID shows albumID. Tracking a message
		// twice keeps the first album.
		Track(ctx context.Context, messageID string, albumID int) error
		// AlbumFor returns the album messageID shows; found is false for a
		// message that was never tracked.
		AlbumFor(ctx context.Context, messageID string) (albumID int, found bool, err error)
	}

	// EventsRepo is the outbox of events for webhooks and feeds.
	EventsRepo interface {
		Append(ctx context.Context, typ entity.EventType, data []byte) (entity.Event, error)
		// After returns up to limit events with an id above after, oldest
		// first, of the given types (every type when types is empty).
		After(ctx context.Context, after int64, types []entity.EventType, limit int) ([]entity.Event, error)
		// LatestID is the newest event's id, 0 when there is none.
		LatestID(ctx context.Context) (int64, error)
		// DeleteBefore removes the events older than t.
		DeleteBefore(ctx context.Context, t time.Time) (int64, error)
	}

	// WebhooksRepo stores the webhooks and how their deliveries are going.
	WebhooksRepo interface {
		List(ctx context.Context) ([]entity.Webhook, error)
		// Get returns one webhook with its secret.
		Get(ctx context.Context, id int64) (entity.Webhook, bool, error)
		Create(ctx context.Context, w entity.Webhook) (entity.Webhook, error)
		// Update writes the fields the dashboard sets: name, url, event
		// types, enabled, and the secret.
		Update(ctx context.Context, w entity.Webhook) (entity.Webhook, error)
		Delete(ctx context.Context, id int64) (bool, error)
		// SaveDelivery writes the delivery state: cursor, failures, next
		// attempt, last status and error, last delivery.
		SaveDelivery(ctx context.Context, w *entity.Webhook) error
	}

	// CustomCommandsRepo stores the Discord commands added from the
	// dashboard.
	CustomCommandsRepo interface {
		// List returns every command with its secret, by name.
		List(ctx context.Context) ([]entity.CustomCommand, error)
		Get(ctx context.Context, id int64) (entity.CustomCommand, bool, error)
		// Create inserts a command; a name already taken is
		// entity.ErrInvalidCustomCommand.
		Create(ctx context.Context, c *entity.CustomCommand) (entity.CustomCommand, error)
		// Update writes the fields the dashboard sets, and the secret.
		Update(ctx context.Context, c *entity.CustomCommand) (entity.CustomCommand, error)
		Delete(ctx context.Context, id int64) (bool, error)
		// SaveCall records how the latest call went.
		SaveCall(ctx context.Context, id int64, status int, errText string, at time.Time) error
	}

	// AnnotationsRepo stores what annotation workers found on files.
	AnnotationsRepo interface {
		// Pending returns up to limit live files of the given media kinds
		// with no annotation of kind yet (or a failed one with attempts
		// left), newest first, and how many wait in all.
		Pending(ctx context.Context, kind string, mediaKinds []string, limit int) ([]entity.PendingAnnotation, int, error)
		// Save writes a worker's result; a failure counts one more attempt.
		Save(ctx context.Context, a *entity.Annotation) error
		// ListByImage returns every annotation of one file.
		ListByImage(ctx context.Context, imageID int) ([]entity.Annotation, error)
		// ListByAlbum returns the done annotations of kind on an album's live
		// files; every kind when kind is empty.
		ListByAlbum(ctx context.Context, albumID int, kind string) ([]entity.Annotation, error)
		// Kinds reports, per kind, how many files are done and failed.
		Kinds(ctx context.Context) ([]entity.AnnotationKindStatus, error)
		// Reset drops the annotations of kind, or only its failed ones, so
		// workers go over those files again.
		Reset(ctx context.Context, kind string, failedOnly bool) (int64, error)
	}

	// AlbumFilesRepo stores the sidecar files a sync carries with albums.
	AlbumFilesRepo interface {
		// ListByAlbum returns an album's files by name, the removed ones too
		// when withDeleted.
		ListByAlbum(ctx context.Context, albumID int, withDeleted bool) ([]entity.AlbumFile, error)
		// Get returns an album's live file by name; found is false without one.
		Get(ctx context.Context, albumID int, name string) (f entity.AlbumFile, found bool, err error)
		// Find returns the row for one file of a source, removed or not.
		Find(ctx context.Context, source string, fileID int64) (f entity.AlbumFile, found bool, err error)
		// Upsert writes a file keyed by its source and file id, bringing a
		// removed one back.
		Upsert(ctx context.Context, f entity.AlbumFile) error
		// SoftDeleteNotIn retires an album's files from source whose ids are
		// not in fileIDs, and returns the names of those it retired.
		SoftDeleteNotIn(ctx context.Context, albumID int, source string, fileIDs []int64) ([]string, error)
	}

	// APIKeysRepo stores the per-client API keys, by the hash of their secret.
	APIKeysRepo interface {
		Create(ctx context.Context, key entity.APIKey, hash string) (entity.APIKey, error)
		// List returns every key, revoked ones included, newest first.
		List(ctx context.Context) ([]entity.APIKey, error)
		// FindByHash returns the key whose secret hashes to hash, revoked or
		// not; found is false when there is none.
		FindByHash(ctx context.Context, hash string) (key entity.APIKey, found bool, err error)
		// Revoke stamps revoked_at; found is false for an unknown id. A key
		// already revoked keeps its first stamp.
		Revoke(ctx context.Context, id int64) (found bool, err error)
		// TouchUsed stamps last_used_at with now.
		TouchUsed(ctx context.Context, id int64) error
	}

	// AppSettingsRepo persists global runtime settings (single row).
	AppSettingsRepo interface {
		Get(ctx context.Context) (entity.AppSettings, bool, error)
		Upsert(ctx context.Context, s entity.AppSettings) (entity.AppSettings, error)
	}

	// AdminAuditRepo stores admin action audit logs.
	AdminAuditRepo interface {
		Insert(ctx context.Context, log entity.AdminAuditLog) error
		// List returns entries newest first. Metadata is never nil: an entry
		// recorded without any reads back as an empty object.
		List(ctx context.Context, q AuditLogListQuery, offset, limit int) ([]entity.AdminAuditLog, error)
		Count(ctx context.Context, q AuditLogListQuery) (int, error)
		// Actions returns the distinct actions recorded so far, sorted, so the
		// dashboard filter does not have to hardcode them.
		Actions(ctx context.Context) ([]string, error)
	}

	// SyncEventsRepo stores per-album discovery events from pCloud sync runs.
	SyncEventsRepo interface {
		// Insert stores one event and returns it with ID and CreatedAt filled in.
		Insert(ctx context.Context, ev entity.SyncEvent) (entity.SyncEvent, error)
		// List returns events newest-first with offset/limit pagination.
		List(ctx context.Context, offset, limit int) ([]entity.SyncEvent, error)
		Count(ctx context.Context) (int, error)
		// GetByID returns one event by primary key.
		GetByID(ctx context.Context, id int64) (entity.SyncEvent, error)
		// LatestAt returns the created_at of the most recent event, or nil when
		// no sync event has ever been recorded.
		LatestAt(ctx context.Context) (*time.Time, error)
	}

	// TaskRunsRepo stores one durable row per execution of a scheduled send, a
	// sync, or anything an ingest client reports. Unlike the in-memory job
	// manager it survives restarts and accepts writes from outside the process.
	TaskRunsRepo interface {
		// Insert stores a run and returns it with ID and CreatedAt filled in.
		Insert(ctx context.Context, run entity.TaskRun) (entity.TaskRun, error)
		// Complete replaces a run's outcome (status, finish time, summary,
		// detail, error), leaving what identifies the run untouched.
		Complete(ctx context.Context, id int64, outcome entity.TaskRun) (entity.TaskRun, error)
		List(ctx context.Context, q TaskRunListQuery, offset, limit int) ([]entity.TaskRun, error)
		Count(ctx context.Context, q TaskRunListQuery) (int, error)
		// Sources returns the distinct source values present, so the dashboard
		// filter does not have to hardcode which clients report runs.
		Sources(ctx context.Context) ([]string, error)
		// PruneBefore hard-deletes runs that started before cutoff, returning
		// how many went.
		PruneBefore(ctx context.Context, cutoff time.Time) (int64, error)
	}

	// ImageTextsRepo stores the text read off each picture. Only live pictures
	// from a managed media source, in an album that is not missing, count: the
	// queries below apply that filter themselves.
	ImageTextsRepo interface {
		// Pending returns up to limit pictures the reader has yet to read,
		// newest first, and how many are waiting in all.
		Pending(ctx context.Context, limit int) ([]entity.PendingImageText, int, error)
		// Save upserts a reader's result, counting the attempt. A row a person
		// corrected is left alone; saved reports whether the write happened.
		Save(ctx context.Context, t *entity.ImageText) (saved bool, err error)
		// SaveEdited stores text a person typed, marking the row edited.
		SaveEdited(ctx context.Context, imageID int, text string) (entity.ImageText, error)
		// Get returns one picture's row, or entity.ErrImageTextNotFound.
		Get(ctx context.Context, imageID int) (entity.ImageText, error)
		// Status counts how far the reader has got. LastRun is left nil.
		Status(ctx context.Context) (entity.ImageTextStatus, error)
		// Reset deletes rows so their pictures are read again: the failed ones
		// only, or every row but the edited ones.
		Reset(ctx context.Context, failedOnly bool) (int64, error)
		// ResetImages deletes the rows of the given pictures so they are read
		// again. Edited rows are kept.
		ResetImages(ctx context.Context, imageIDs []int) (int64, error)
		// Search returns pictures whose search_text contains the normalised
		// query, newest first, and the total number of matches.
		Search(ctx context.Context, normalizedQuery string, offset, limit int) ([]entity.ImageTextHit, int, error)
	}

	// SystemRepo provides system-level checks.
	SystemRepo interface {
		Ping(ctx context.Context) error
	}

	// StatsRepo answers the dashboard's aggregate questions about the library
	// and its activity. Read-only. Every media count excludes soft-deleted
	// files, and every album count or ranking excludes missing albums.
	StatsRepo interface {
		// Library counts albums (live and missing) and files (live ones by
		// kind with their bytes, and the soft-deleted ones).
		Library(ctx context.Context) (entity.LibraryTotals, error)
		// Folders totals live albums and their live files per album
		// folder path (source_path with its slashes trimmed;
		// entity.StatsFolderNone when there is none).
		Folders(ctx context.Context) ([]entity.FolderStats, error)
		// Daily buckets live files created, and task runs started, at or
		// after since by calendar date in tz (an IANA zone name), oldest
		// first. Days with no activity are absent; the caller fills them in.
		Daily(ctx context.Context, since time.Time, tz string) ([]entity.DailyStats, error)
		// TopRated returns up to limit albums with a positive rating,
		// highest first.
		TopRated(ctx context.Context, limit int) ([]entity.AlbumStat, error)
		// LeastRecentlySent returns up to limit albums, never-sent ones
		// first, then the oldest last_sent_at.
		LeastRecentlySent(ctx context.Context, limit int) ([]entity.AlbumStat, error)
		// SendModes counts albums per send_mode. Modes no album uses are
		// absent.
		SendModes(ctx context.Context) (map[string]int, error)
	}

	// DigestRepo reads what a digest rule reports: what arrived during a
	// period and where the library stands, inside one rule's album scope.
	DigestRepo interface {
		// Summarize fills an entity.DigestSummary for q. Albums whose folder
		// went missing and soft-deleted files count nowhere in it.
		Summarize(ctx context.Context, q *DigestQuery) (entity.DigestSummary, error)
	}

	// MediaSource abstracts a source of media files (pCloud, local filesystem, ...).
	// Which roots to walk is the implementation's own concern (e.g. the pCloud
	// client holds its configured folder IDs) so callers never handle source-specific
	// identifiers.
	MediaSource interface {
		// ListMedia walks every configured root and returns every file found
		// inside a folder: pictures and videos, and the rest as kind "file"
		// for the sync to keep or drop. Each carries its immediate parent
		// folder name as the album name, plus that folder's source id when the
		// source has one.
		ListMedia(ctx context.Context) ([]MediaEntry, error)
		// ResolveDownloadURL returns a URL suitable for downloading m's file
		// content. May be temporary/IP-bound depending on the source.
		ResolveDownloadURL(ctx context.Context, m entity.Image) (string, error)
		// ResolveShareURL returns a permanent, non-IP-bound public share URL for
		// m. The link never expires, so callers persist it rather than
		// regenerating per request.
		ResolveShareURL(ctx context.Context, m entity.Image) (string, error)
		// ThumbURL turns a share URL from ResolveShareURL into a direct thumbnail
		// URL that renders in an <img> tag without auth. Pass an empty size for
		// the default geometry. Returns "" when shareURL carries no usable
		// thumbnail, leaving the fallback to the caller.
		ThumbURL(shareURL string, m entity.Image, size string) string
		// OpenMedia streams m's bytes for the viewer's media proxy, from the
		// server's side of the connection — which is the point: pCloud's
		// download links are bound to the IP that requested them, so a phone
		// can never fetch one directly. variant Thumb asks for a downscaled
		// still and gets the original from a source that cannot make one.
		// byteRange is an HTTP Range header value forwarded to the source;
		// empty fetches the whole file.
		OpenMedia(ctx context.Context, m entity.Image, variant entity.MediaVariant, byteRange string) (MediaStream, error)
	}
)
