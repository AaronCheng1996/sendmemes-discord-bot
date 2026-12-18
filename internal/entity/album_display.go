package entity

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
)

// AlbumDisplay says how a viewer (sendmemes-web) should present an album. It
// is independent of the send mode, which is about Discord: an album can post a
// random handful each day and still read as a comic on the site.
//
// Besides the built-in values, any renderer id a viewer plugin registers is
// accepted, so a private plugin can claim albums without this code knowing
// about it. A viewer that does not have the named renderer falls back to the
// mode's default (see SendModeSpec.Display).
type AlbumDisplay string

const (
	// AlbumDisplayAuto leaves the choice to the send mode: Order reads as a
	// comic, everything else as a grid. It is the stored default.
	AlbumDisplayAuto AlbumDisplay = ""
	// AlbumDisplayGrid shows the album as a thumbnail grid.
	AlbumDisplayGrid AlbumDisplay = "grid"
	// AlbumDisplayReader shows the album as a vertical reader, page by page.
	AlbumDisplayReader AlbumDisplay = "reader"
)

// ErrInvalidAlbumDisplay is returned for a display value that is neither a
// built-in one nor a well-formed renderer id.
var ErrInvalidAlbumDisplay = errors.New("invalid album display")

// displayIDPattern is what a renderer id must look like: short, lower case,
// safe to put in a URL or a CSS class.
var displayIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)

// DisplaySpec describes one built-in display value for the dashboard's menu.
type DisplaySpec struct {
	Value AlbumDisplay `json:"value"`
	Label string       `json:"label"`
	Help  string       `json:"help"`
}

// Displays lists the built-in display values. A plugin's renderer id is
// accepted too; the dashboard offers a free-text entry for it.
func Displays() []DisplaySpec {
	return []DisplaySpec{
		{Value: AlbumDisplayAuto, Label: "Auto", Help: "Follow the send mode: Order reads as a comic, the rest as a grid"},
		{Value: AlbumDisplayGrid, Label: "Grid", Help: "A thumbnail grid"},
		{Value: AlbumDisplayReader, Label: "Reader", Help: "A vertical reader, page after page"},
	}
}

// ParseAlbumDisplay normalizes and validates a display value. It trims and
// lower-cases it; "" and "auto" both mean AlbumDisplayAuto.
func ParseAlbumDisplay(s string) (AlbumDisplay, error) {
	v := strings.ToLower(strings.TrimSpace(s))
	if v == "" || v == "auto" {
		return AlbumDisplayAuto, nil
	}

	if !displayIDPattern.MatchString(v) {
		return "", fmt.Errorf("%w: %q (want auto, grid, reader or a renderer id of a-z, 0-9, '.', '_' and '-')",
			ErrInvalidAlbumDisplay, s)
	}

	return AlbumDisplay(v), nil
}

// EffectiveDisplay is the display a viewer should use: the album's own when it
// set one, else its send mode's default.
func (a *Album) EffectiveDisplay() AlbumDisplay {
	if a.Display != AlbumDisplayAuto {
		return a.Display
	}

	if spec, ok := LookupSendMode(a.SendMode); ok && spec.Display != AlbumDisplayAuto {
		return spec.Display
	}

	return AlbumDisplayGrid
}

// MaxAlbumAttributesBytes bounds one album's attributes. They travel with
// every album card the viewer lists, so they are meant for a few settings,
// not for content.
const MaxAlbumAttributesBytes = 16 << 10

// maxAttributeKeyLen bounds one top-level attribute key.
const maxAttributeKeyLen = 64

// ErrInvalidAlbumAttributes is returned for attributes that are not a JSON
// object, are too large, or use an unusable key.
var ErrInvalidAlbumAttributes = errors.New("invalid album attributes")

// emptyAttributes is an album with no attributes, and jsonNull the JSON null
// that means the same on input.
const (
	emptyAttributes = "{}"
	jsonNull        = "null"
)

// NormalizeAlbumAttributes validates raw as an album's attributes and returns
// it compacted. Empty input and null both mean "no attributes" ({}).
//
// Attributes are free-form: the bot stores them and hands them to the viewer
// and to plugins, and never reads them itself. By convention a plugin keeps
// its settings under one top-level key named after it, so two plugins cannot
// trip over each other.
func NormalizeAlbumAttributes(raw json.RawMessage) (json.RawMessage, error) {
	obj, err := decodeAttributes(raw, "attributes")
	if err != nil {
		return nil, err
	}

	return encodeAttributes(obj)
}

// decodeAttributes reads raw as a JSON object; empty input and null are an
// empty one. what names raw in the error.
func decodeAttributes(raw json.RawMessage, what string) (map[string]json.RawMessage, error) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || string(raw) == jsonNull {
		return map[string]json.RawMessage{}, nil
	}

	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil || obj == nil {
		return nil, fmt.Errorf("%w: the %s must be a JSON object", ErrInvalidAlbumAttributes, what)
	}

	return obj, nil
}

// MergeAlbumAttributes lays patch over base one top-level key at a time: a key
// in patch replaces base's, a key set to null removes it, and a key patch does
// not name is kept. It is how a batch edit changes one plugin's settings on
// many albums without touching the others'.
func MergeAlbumAttributes(base, patch json.RawMessage) (json.RawMessage, error) {
	merged, err := decodeAttributes(base, "stored attributes")
	if err != nil {
		return nil, err
	}

	changes, err := decodeAttributes(patch, "change")
	if err != nil {
		return nil, err
	}

	for k, v := range changes {
		if string(bytes.TrimSpace(v)) == jsonNull {
			delete(merged, k)
			continue
		}

		merged[k] = v
	}

	return encodeAttributes(merged)
}

// encodeAttributes checks obj's keys and size and encodes it with sorted keys,
// so equal attributes store as equal text.
func encodeAttributes(obj map[string]json.RawMessage) (json.RawMessage, error) {
	for _, k := range slices.Sorted(maps.Keys(obj)) {
		if strings.TrimSpace(k) == "" || len(k) > maxAttributeKeyLen {
			return nil, fmt.Errorf("%w: key %q must be 1 to %d characters", ErrInvalidAlbumAttributes, k, maxAttributeKeyLen)
		}
	}

	out, err := json.Marshal(obj)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidAlbumAttributes, err)
	}

	var compact bytes.Buffer
	if err = json.Compact(&compact, out); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidAlbumAttributes, err)
	}

	if compact.Len() > MaxAlbumAttributesBytes {
		return nil, fmt.Errorf("%w: %d bytes, at most %d", ErrInvalidAlbumAttributes, compact.Len(), MaxAlbumAttributesBytes)
	}

	return compact.Bytes(), nil
}

// HasAttributes reports whether the album carries any attributes.
func (a *Album) HasAttributes() bool {
	s := string(bytes.TrimSpace(a.Attributes))
	return s != "" && s != jsonNull && s != emptyAttributes
}

// AlbumEdit is what the dashboard sets on one album. Display and Attributes are
// optional on an update: nil keeps the album's own, so a client that predates
// them cannot wipe them by leaving them out.
type AlbumEdit struct {
	Name           string
	SendMode       AlbumSendMode
	SendConfigJSON string
	Display        *AlbumDisplay
	Attributes     json.RawMessage
}
