package entity

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// Delivery rule trigger types.
const (
	// TriggerNewAlbum fires when a pCloud sync creates a new album.
	TriggerNewAlbum = "new_album"
	// TriggerNewFiles fires when a pCloud sync adds files to an existing album.
	TriggerNewFiles = "new_files"
	// TriggerScheduled fires every SendInterval with a random album.
	TriggerScheduled = "scheduled"
	// TriggerDigest fires every SendInterval with a recap of what the library
	// gained since the previous fire, instead of an album.
	TriggerDigest = "digest"
	// TriggerCatalog keeps one forum post per album: a sync's new album opens
	// one, its later files go into it, and a backfill posts the albums the
	// catalog does not have yet. Its channel is a forum or media channel.
	TriggerCatalog = "catalog"
)

// DeliveryRule is one configurable Discord delivery rule. Scheduled rules post a
// random album every SendInterval; digest rules post a recap of the period on
// the same kind of schedule; new_album / new_files rules post freshly
// discovered media when a sync run reports it.
type DeliveryRule struct {
	ID           int64  `json:"id"`
	Name         string `json:"name"`
	GuildID      string `json:"guild_id"`
	TriggerType  string `json:"trigger_type"`
	ChannelID    string `json:"channel_id"`
	SendInterval string `json:"send_interval,omitempty"` // scheduled and digest
	HistorySize  int    `json:"history_size"`            // scheduled only
	Enabled      bool   `json:"enabled"`
	// MessageStyle overrides the app defaults for this rule's posts. Unset
	// fields inherit; the album's own config overrides whatever survives here.
	MessageStyle MessageStyle `json:"message_style"`
	// AlbumFilter narrows the rule to part of the library by folder path. The
	// zero value covers every album. A scheduled rule uses it to shrink the pool
	// it draws from; an event rule uses it to ignore albums outside its subtree.
	AlbumFilter AlbumPathFilter `json:"album_filter"`
	// Selection is how a scheduled draw weighs the albums it may pick. Event
	// rules store it but never draw, so it has no effect on them.
	Selection AlbumSelection `json:"selection"`
	// SendMode overrides the album's own send mode for a scheduled rule's
	// draws and a catalog rule's posts. Empty lets every album post in its own
	// mode. No other trigger carries one: nothing else posts through an
	// album's mode (see TriggerUsesSendMode).
	SendMode  AlbumSendMode `json:"send_mode"`
	CreatedAt time.Time     `json:"created_at,omitempty"`
	UpdatedAt time.Time     `json:"updated_at,omitempty"`

	// NextRunAt and ScheduleDescription are computed on read for the rules that
	// fire on a schedule (never persisted) so the UI can show when a rule will
	// next fire.
	NextRunAt           *time.Time `json:"next_run_at,omitempty"`
	ScheduleDescription string     `json:"schedule_description,omitempty"`
}

// ErrInvalidTriggerType is returned by ParseTriggerType for an unknown trigger.
var ErrInvalidTriggerType = errors.New("invalid trigger type")

// ParseTriggerType validates a trigger-type string.
func ParseTriggerType(s string) (string, error) {
	t := strings.TrimSpace(s)
	switch t {
	case TriggerNewAlbum, TriggerNewFiles, TriggerScheduled, TriggerDigest, TriggerCatalog:
		return t, nil
	default:
		return "", fmt.Errorf("%w: %q (want new_album, new_files, scheduled, digest, or catalog)", ErrInvalidTriggerType, s)
	}
}

// TriggerFiresOnSchedule reports whether rules of this trigger type run off
// their send_interval rather than off a sync event. Those are the rules that
// need a valid interval and get a computed next run.
func TriggerFiresOnSchedule(trigger string) bool {
	return trigger == TriggerScheduled || trigger == TriggerDigest
}

// TriggerUsesSendMode reports whether rules of this trigger type post albums in
// an album send mode, and so may override it: a scheduled draw, and a catalog
// post's first message. A digest posts a recap and the event rules post the
// files a sync found, so a mode kept on them would read as if it did something.
func TriggerUsesSendMode(trigger string) bool {
	return trigger == TriggerScheduled || trigger == TriggerCatalog
}

// SyncEventTriggerType maps a sync event type to the delivery-rule trigger that
// should fire for it. Events that report a removal or a rename map to no
// trigger at all (empty string): they exist for the activity log, and posting an
// album's files to Discord because they just disappeared would be absurd.
func SyncEventTriggerType(eventType string) string {
	switch eventType {
	case SyncEventAlbumCreated:
		return TriggerNewAlbum
	case SyncEventFilesAdded:
		return TriggerNewFiles
	default:
		return ""
	}
}

// Style exposes the rule's presentation overrides as a message-style layer,
// sitting between the app defaults and the album's own config.
func (r DeliveryRule) Style() MessageStyle { return r.MessageStyle }
