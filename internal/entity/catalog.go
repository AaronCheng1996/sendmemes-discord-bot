package entity

import (
	"errors"
	"time"
)

// ErrNotCatalogRule is returned when a catalog action names a rule of another
// trigger type.
var ErrNotCatalogRule = errors.New("not a catalog rule")

// CatalogPost is the forum post an album catalog keeps for one album.
type CatalogPost struct {
	// ChannelID is the forum the post lives in.
	ChannelID string `json:"channel_id"`
	AlbumID   int    `json:"album_id"`
	// ThreadID is the post. Discord gives a forum post and its first message
	// the same id, so it is the starter message's id as well.
	ThreadID string `json:"thread_id"`
	// RuleID is the catalog rule that opened the post; 0 once that rule is
	// deleted. Posts belong to the forum, so another rule there reuses them.
	RuleID    int64     `json:"rule_id,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// CatalogBackfillResult reports one pass that posted the albums a catalog did
// not have yet.
type CatalogBackfillResult struct {
	RuleID    int64  `json:"rule_id"`
	ChannelID string `json:"channel_id"`
	// Pending is how many albums in the rule's scope had no post when the
	// pass began.
	Pending int `json:"pending"`
	Posted  int `json:"posted"`
	Failed  int `json:"failed"`
	// Stopped says why the pass ended before working through Pending, empty
	// when it did not.
	Stopped string `json:"stopped,omitempty"`
	// Failures names the albums that could not be posted and why, capped.
	Failures []string `json:"failures,omitempty"`
}
