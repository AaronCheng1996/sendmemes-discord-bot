package entity

import (
	"errors"
	"time"
)

// ErrInvalidTimeZone is returned for a tz that is not an IANA zone name.
var ErrInvalidTimeZone = errors.New("invalid time zone")

// StatsFolderNone is the folder name albums with no recorded source path are
// grouped under.
const StatsFolderNone = "(none)"

// StatsReport is the dashboard's overview of the library and what has been
// happening to it. Every media count excludes soft-deleted files.
type StatsReport struct {
	GeneratedAt time.Time `json:"generated_at"`
	// Days and TZ echo the window the daily series covers.
	Days int    `json:"days"`
	TZ   string `json:"tz"`

	Library LibraryTotals `json:"library"`
	// Folders groups live albums by folder, largest first, at the shallowest
	// level of their source paths that splits the library in two or more:
	// the configured roots when there are several, the folders inside the
	// root when there is one.
	Folders []FolderStats `json:"folders"`
	// Daily has exactly Days entries, oldest first, ending today in TZ.
	Daily []DailyStats `json:"daily"`
	// TopRated lists rated albums, highest first.
	TopRated []AlbumStat `json:"top_rated"`
	// LeastRecentlySent lists albums never sent first, then the longest
	// unsent.
	LeastRecentlySent []AlbumStat `json:"least_recently_sent"`
	// SendModes counts live albums per send mode, every mode present.
	SendModes map[string]int `json:"send_modes"`
}

// LibraryTotals sizes the whole library.
type LibraryTotals struct {
	// Albums counts albums whose folder is still there; MissingAlbums the
	// ones a sync flagged as gone.
	Albums        int `json:"albums"`
	MissingAlbums int `json:"missing_albums"`
	// Images, Videos and Bytes cover live files only.
	Images int   `json:"images"`
	Videos int   `json:"videos"`
	Bytes  int64 `json:"bytes"`
	// DeletedFiles counts the files a sync soft-deleted.
	DeletedFiles int `json:"deleted_files"`
}

// FolderStats is one folder's share of the library.
type FolderStats struct {
	Path   string `json:"path"`
	Albums int    `json:"albums"`
	Images int    `json:"images"`
	Videos int    `json:"videos"`
	Bytes  int64  `json:"bytes"`
}

// DailyStats is one calendar day of activity.
type DailyStats struct {
	// Date is the calendar date in the report's time zone, YYYY-MM-DD.
	Date string `json:"date"`
	// NewImages and NewVideos count files that arrived that day and are
	// still live.
	NewImages int `json:"new_images"`
	NewVideos int `json:"new_videos"`
	// ScheduledSends counts scheduled sends that succeeded; SyncRuns every
	// sync run, whatever its outcome; FailedRuns failed runs from any
	// source. All three come from task_runs, which keeps 30 days.
	ScheduledSends int `json:"scheduled_sends"`
	SyncRuns       int `json:"sync_runs"`
	FailedRuns     int `json:"failed_runs"`
}

// AlbumStat is one album in a ranking.
type AlbumStat struct {
	AlbumID        int    `json:"album_id"`
	AlbumName      string `json:"album_name"`
	PositiveRating int    `json:"positive_rating"`
	MediaCount     int    `json:"media_count"`
	// LastSentAt is null for an album never sent.
	LastSentAt *time.Time `json:"last_sent_at"`
}
