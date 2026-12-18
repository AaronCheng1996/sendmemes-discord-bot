package entity

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// AppOptions are the runtime settings kept as one JSON document in
// app_settings.options. A new setting is a field here, not a column and a
// migration. Every field's zero value is the behavior from before it existed.
type AppOptions struct {
	// RatingEmojis are the reactions that rate an album when added to a post
	// that shows one. Empty means any reaction counts. An entry is a unicode
	// emoji, a custom emoji's name, or its name:id.
	RatingEmojis []string `json:"rating_emojis,omitempty"`
}

const (
	maxRatingEmojis   = 20
	maxRatingEmojiLen = 100
)

// ErrInvalidAppOptions is returned for an options patch that does not decode
// or does not validate.
var ErrInvalidAppOptions = errors.New("invalid options")

// ParseAppOptions decodes a stored document. Empty input yields the zero value.
// Unknown keys are ignored here, so a newer build's document still reads.
func ParseAppOptions(raw string) (AppOptions, error) {
	var o AppOptions
	if raw = strings.TrimSpace(raw); raw == "" {
		return o, nil
	}
	if err := json.Unmarshal([]byte(raw), &o); err != nil {
		return AppOptions{}, fmt.Errorf("parse app options: %w", err)
	}

	return o, nil
}

// JSON encodes the options for storage.
func (o AppOptions) JSON() string {
	b, err := json.Marshal(o)
	if err != nil {
		return "{}"
	}

	return string(b)
}

// ApplyPatch returns o with the fields present in patch replaced, after
// validating the result. A key that is not an option is an error, so a typo
// is reported rather than silently dropped.
func (o AppOptions) ApplyPatch(patch json.RawMessage) (AppOptions, error) {
	out := o
	if len(bytes.TrimSpace(patch)) == 0 {
		return out, nil
	}

	// The decoder fills a slice in place, so out needs backing arrays of its
	// own or the patch would write through to o.
	out.RatingEmojis = slices.Clone(o.RatingEmojis)

	dec := json.NewDecoder(bytes.NewReader(patch))
	dec.DisallowUnknownFields()

	if err := dec.Decode(&out); err != nil {
		return o, fmt.Errorf("%w: %w", ErrInvalidAppOptions, err)
	}

	if err := out.normalize(); err != nil {
		return o, err
	}

	return out, nil
}

// normalize trims and deduplicates the lists and enforces their limits.
func (o *AppOptions) normalize() error {
	emojis := make([]string, 0, len(o.RatingEmojis))
	seen := map[string]bool{}

	for _, e := range o.RatingEmojis {
		e = strings.TrimSpace(e)
		if e == "" || seen[e] {
			continue
		}
		if len(e) > maxRatingEmojiLen {
			return fmt.Errorf("%w: rating emoji %q is too long", ErrInvalidAppOptions, e)
		}

		seen[e] = true
		emojis = append(emojis, e)
	}

	if len(emojis) > maxRatingEmojis {
		return fmt.Errorf("%w: at most %d rating emojis", ErrInvalidAppOptions, maxRatingEmojis)
	}

	o.RatingEmojis = emojis

	return nil
}

// CountsAsRating reports whether a reaction with this emoji rates an album. A
// unicode emoji has only a name; a custom one has a name and an id.
func (o AppOptions) CountsAsRating(name, id string) bool {
	if len(o.RatingEmojis) == 0 {
		return true
	}

	for _, e := range o.RatingEmojis {
		if e == name || (id != "" && (e == id || e == name+":"+id)) {
			return true
		}
	}

	return false
}

// Reaction is one reaction added to a Discord message.
type Reaction struct {
	ChannelID string
	MessageID string
	// EmojiName is the unicode emoji, or a custom emoji's name.
	EmojiName string
	// EmojiID is set for a custom emoji only.
	EmojiID string
}
