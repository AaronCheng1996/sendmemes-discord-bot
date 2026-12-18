// Package entity defines main entities for business logic.
package entity

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

type AlbumSendMode string

const (
	AlbumSendModeOrder  AlbumSendMode = "Order"
	AlbumSendModeRandom AlbumSendMode = "Random"
	AlbumSendModeSingle AlbumSendMode = "Single"
	AlbumSendModeVideo  AlbumSendMode = "Video"
	AlbumSendModeCustom AlbumSendMode = "Custom"
)

// ErrInvalidSendMode is returned for a send mode that is not in SendModes.
var ErrInvalidSendMode = errors.New("invalid album send mode")

// ParseAlbumSendMode normalizes and validates a send-mode string.
// It trims surrounding whitespace; an empty string defaults to Random.
// Any mode in SendModes is accepted; any other value is an error.
func ParseAlbumSendMode(s string) (AlbumSendMode, error) {
	mode := AlbumSendMode(strings.TrimSpace(s))
	if mode == "" {
		return AlbumSendModeRandom, nil
	}

	if _, ok := LookupSendMode(mode); !ok {
		return "", fmt.Errorf("%w: %q (want one of %s)", ErrInvalidSendMode, mode, strings.Join(sendModeNames(), ", "))
	}

	return mode, nil
}

// ParseRuleSendMode validates a delivery rule's send-mode override. Unlike an
// album's own mode, empty is a value of its own here: it means "each album posts
// in its own mode", so it is kept rather than turned into Random.
func ParseRuleSendMode(s string) (AlbumSendMode, error) {
	if strings.TrimSpace(s) == "" {
		return "", nil
	}

	return ParseAlbumSendMode(s)
}

// AlbumSendConfig holds per-album delivery overrides parsed from
// Album.SendConfigJSON. All fields are optional; the zero value means "use the
// mode's default behavior". Custom mode reads every field; other modes honor
// BatchSize and Caption (see internal/controller/discord.deliverAlbum).
type AlbumSendConfig struct {
	BatchSize    int    `json:"batch_size,omitempty"`    // overrides the default per-message image count
	IncludeCover *bool  `json:"include_cover,omitempty"` // nil = default (include); false = exclude the cover
	Ordered      bool   `json:"ordered,omitempty"`       // true = natural filename order instead of random
	Caption      string `json:"caption,omitempty"`       // message body; overrides the rule's caption template
	NSFW         bool   `json:"nsfw,omitempty"`          // true = prefix attachment filenames with SPOILER_
	Title        string `json:"title,omitempty"`         // headline; overrides the rule's title template
	UseEmbed     *bool  `json:"use_embed,omitempty"`     // nil = inherit the rule/app preference
	// Embed-only overrides; see entity.MessageStyle for the full list.
	Color         string `json:"color,omitempty"`
	Footer        string `json:"footer,omitempty"`
	Author        string `json:"author,omitempty"`
	URL           string `json:"url,omitempty"`
	ShowImage     *bool  `json:"show_image,omitempty"`
	ShowThumbnail *bool  `json:"show_thumbnail,omitempty"`
	ShowTimestamp *bool  `json:"show_timestamp,omitempty"`
}

// Style exposes the album's presentation overrides as the top message-style
// layer, applied after the app defaults and the delivery rule.
func (c AlbumSendConfig) Style() MessageStyle {
	return MessageStyle{
		UseEmbed: c.UseEmbed, Title: c.Title, Body: c.Caption,
		Color: c.Color, Footer: c.Footer, Author: c.Author, URL: c.URL,
		ShowImage: c.ShowImage, ShowThumbnail: c.ShowThumbnail, ShowTimestamp: c.ShowTimestamp,
	}
}

// ParseAlbumSendConfig decodes raw (an album's stored send_config_json) into an
// AlbumSendConfig. An empty string or "{}" returns the zero value with no
// error — that is the common case for albums that have never set any config.
func ParseAlbumSendConfig(raw string) (AlbumSendConfig, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "{}" {
		return AlbumSendConfig{}, nil
	}
	var cfg AlbumSendConfig
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		return AlbumSendConfig{}, fmt.Errorf("invalid album send config: %w", err)
	}
	return cfg, nil
}

var (
	// ErrInvalidSendConfigPatch is returned when a batch change to album send
	// configs names a field that does not exist or gives one the wrong type.
	ErrInvalidSendConfigPatch = errors.New("invalid send config change")
	// ErrInvalidAlbumBatch is returned for a batch edit that cannot be
	// applied as asked: nothing selected, nothing to change, a bad mode.
	ErrInvalidAlbumBatch = errors.New("invalid album batch")
)

// AlbumBatchChange is one edit the dashboard lays over many albums at once.
type AlbumBatchChange struct {
	// SendMode sets every album's mode; empty keeps each album's own.
	SendMode AlbumSendMode
	// Config is laid over each album's send config with ApplyPatch.
	Config json.RawMessage
	// Display sets every album's display; nil keeps each album's own.
	Display *AlbumDisplay
	// Attributes is laid over each album's attributes with
	// MergeAlbumAttributes; nil leaves them alone.
	Attributes json.RawMessage
}

// ApplyPatch returns c with patch laid over it, the way the dashboard's batch
// edit changes many albums at once: a field present in patch replaces the
// album's value, a field absent keeps it. null resets one of the inherit-able
// (pointer) fields back to inheriting; a zero value clears any other field. An
// unknown field is an error rather than silently ignored, because a typo would
// otherwise change nothing while reporting success.
//
// c itself is never changed.
func (c *AlbumSendConfig) ApplyPatch(patch json.RawMessage) (AlbumSendConfig, error) {
	out := *c
	if len(bytes.TrimSpace(patch)) == 0 {
		return out, nil
	}

	// The decoder writes through a non-nil pointer rather than replacing it, so
	// the copy needs booleans of its own or the patch would reach c as well.
	for _, p := range []**bool{&out.IncludeCover, &out.UseEmbed, &out.ShowImage, &out.ShowThumbnail, &out.ShowTimestamp} {
		if *p != nil {
			v := **p
			*p = &v
		}
	}

	dec := json.NewDecoder(bytes.NewReader(patch))
	dec.DisallowUnknownFields()

	if err := dec.Decode(&out); err != nil {
		return *c, fmt.Errorf("%w: %w", ErrInvalidSendConfigPatch, err)
	}

	return out, nil
}

// JSON encodes the config for send_config_json. Unset fields are left out, so
// an album with no overrides stores "{}".
func (c *AlbumSendConfig) JSON() string {
	b, err := json.Marshal(c)
	if err != nil {
		// Every field is a plain value or a pointer to one; this cannot fail.
		return "{}"
	}

	return string(b)
}

// IsNSFW reports whether the album is marked NSFW in its send config. A config
// that cannot be read counts as marked: the answer decides who may see the
// album, so the mistake to avoid is showing it.
func (a *Album) IsNSFW() bool {
	cfg, err := ParseAlbumSendConfig(a.SendConfigJSON)
	return err != nil || cfg.NSFW
}

// Album represents a named collection of images (derived from folder name).
type Album struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
	// FolderID is the source's own identifier for the folder backing this album
	// (a pCloud folderid, or a path hash for the local source). The name stays
	// the album's identity; FolderID is what lets a sync follow the folder
	// across a rename instead of creating a blank album beside it. 0 until a
	// sync has seen the folder.
	FolderID int64 `json:"folder_id,omitempty"`
	// SourcePath is the folder's full path from the walked root, the root's own
	// name included (e.g. "Crawler/SomeArtist"). It is what a delivery rule's
	// AlbumPathFilter matches against; the album's identity is still its name.
	// Empty until a sync has seen the folder.
	SourcePath     string        `json:"source_path,omitempty"`
	HasCover       bool          `json:"has_cover"`
	CoverImageID   int           `json:"cover_image_id,omitempty"`
	SendMode       AlbumSendMode `json:"send_mode"`
	SendConfigJSON string        `json:"send_config_json,omitempty"`
	LastSentAt     *time.Time    `json:"last_sent_at,omitempty"`
	PositiveRating int           `json:"positive_rating"`
	// Display is how a viewer presents the album; see AlbumDisplay. Empty is
	// auto, which follows the send mode (EffectiveDisplay).
	Display AlbumDisplay `json:"display"`
	// Attributes is free-form JSON the bot stores but never reads: settings
	// for the viewer and for plugins, a top-level key per plugin by
	// convention. Always an object; {} when nothing is set.
	Attributes json.RawMessage `json:"attributes"`
	// MissingSince is set when a sync run no longer finds the album's source
	// folder. Missing albums keep their rating and config but are excluded from
	// scheduled delivery; the field is cleared automatically if the folder
	// reappears.
	MissingSince *time.Time `json:"missing_since,omitempty"`
	// PreviewURL is resolved on demand by the admin list endpoint (cover image
	// when present, otherwise the lowest-id image in the album). Not persisted.
	PreviewURL string `json:"preview_url,omitempty"`
	// MediaCount is how many live files the album holds. Computed by the admin
	// list query, not stored — the images table is the only truth for it.
	MediaCount int `json:"media_count"`
	// UpdatedAt is when the album's content last changed: the newest live file's
	// arrival, or the album's own creation when it holds nothing. Computed by
	// the admin list query. A send or a rating does not move it — this answers
	// "what got new pictures recently", which is what the dashboard sorts on.
	UpdatedAt *time.Time `json:"updated_at,omitempty"`
	// FilesUpdatedAt is when the album's sidecar files last changed, a
	// retirement included; nil when it never had any. Computed by the list
	// query, so a viewer can tell when to fetch them again.
	FilesUpdatedAt *time.Time `json:"files_updated_at,omitempty"`
}
