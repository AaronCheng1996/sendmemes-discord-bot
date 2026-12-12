package entity

import "time"

// Digest list sizes. A digest is one Discord message, so every list in it is
// capped and reports how many it left out instead of growing with the library.
const (
	// DigestListLimit caps the new-album and updated-album lists.
	DigestListLimit = 10
	// DigestTopLimit caps the top-rated list.
	DigestTopLimit = 5
)

// DigestAlbum is one album line in a digest: what it is called, and either
// what it gained during the period or what it holds, depending on the list.
type DigestAlbum struct {
	ID     int
	Name   string
	Rating int
	// Images and Videos count the period's arrivals in the new and updated
	// lists, and the album's live contents in the top-rated list.
	Images int
	Videos int
}

// Total is Images plus Videos.
func (a DigestAlbum) Total() int { return a.Images + a.Videos }

// DigestSummary is what a digest rule reports for one period, already narrowed
// to the rule's album scope. Missing albums and soft-deleted files are left out
// of every number: a digest describes what can still be posted.
type DigestSummary struct {
	Since time.Time
	Until time.Time

	// NewAlbums lists albums created during the period, oldest first, at most
	// DigestListLimit of them; NewAlbumCount is how many there were in all.
	NewAlbums     []DigestAlbum
	NewAlbumCount int

	// UpdatedAlbums lists albums that already existed and gained files during
	// the period, busiest first; UpdatedAlbumCount is how many there were.
	UpdatedAlbums     []DigestAlbum
	UpdatedAlbumCount int

	// NewImages and NewVideos count every file that arrived during the period,
	// in new and existing albums alike.
	NewImages int
	NewVideos int

	// SentAlbums counts albums whose last scheduled post fell in the period. An
	// album posted twice counts once: only the latest send is recorded.
	SentAlbums int

	// TopAlbums lists the best-rated albums in scope, at most DigestTopLimit,
	// leaving out any nobody has reacted to.
	TopAlbums []DigestAlbum

	// Library totals across the rule's whole scope, not just the period.
	LibraryAlbums int
	LibraryImages int
	LibraryVideos int
}

// NewTotal is every file that arrived during the period.
func (s *DigestSummary) NewTotal() int { return s.NewImages + s.NewVideos }

// LibraryTotal is every live file in scope.
func (s *DigestSummary) LibraryTotal() int { return s.LibraryImages + s.LibraryVideos }

// Quiet reports whether nothing arrived during the period.
func (s *DigestSummary) Quiet() bool {
	return s.NewAlbumCount == 0 && s.UpdatedAlbumCount == 0 && s.NewTotal() == 0
}
