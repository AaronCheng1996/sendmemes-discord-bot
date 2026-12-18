package entity

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"path"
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

	// ViewerDisplays are the renderers the viewer sites' plugins register,
	// listed so the dashboard can offer them by name. An album may still name
	// any renderer id; this list only makes picking one easier.
	ViewerDisplays []DisplaySpec `json:"viewer_displays,omitempty"`

	// AlbumAttributesSchema is a JSON Schema describing album attributes. The
	// dashboard builds the attributes form from it; the bot stores it and
	// does not enforce it, since plugins are what read attributes.
	AlbumAttributesSchema json.RawMessage `json:"album_attributes_schema,omitempty"`

	// SidecarFiles are name patterns (shell globs, case ignored) for files a
	// sync carries along with their album besides pictures and videos. Unset
	// means DefaultSidecarFiles; an empty list carries none.
	SidecarFiles *[]string `json:"sidecar_files,omitempty"`

	// AlbumMergePaths are folders, as delivery rules spell paths, whose
	// subfolders all belong to the folder's own album: a comic with a folder
	// per chapter, say. Files keep their order by subfolder, then by name.
	AlbumMergePaths []string `json:"album_merge_paths,omitempty"`
}

// Sidecars returns the sidecar_files patterns in effect.
func (o AppOptions) Sidecars() []string {
	if o.SidecarFiles == nil {
		return DefaultSidecarFiles()
	}

	return *o.SidecarFiles
}

const (
	maxRatingEmojis   = 20
	maxRatingEmojiLen = 100

	maxSidecarPatterns   = 20
	maxSidecarPatternLen = 100
	maxMergePaths        = 100
	maxMergePathLen      = 500

	maxViewerDisplays    = 50
	maxDisplayLabelLen   = 100
	maxDisplayHelpLen    = 300
	maxAttributeSchemaSz = 32 << 10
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
	out.ViewerDisplays = slices.Clone(o.ViewerDisplays)
	out.AlbumMergePaths = slices.Clone(o.AlbumMergePaths)

	if o.SidecarFiles != nil {
		files := slices.Clone(*o.SidecarFiles)
		out.SidecarFiles = &files
	}
	// json.RawMessage decodes by appending to its own array, so that too.
	out.AlbumAttributesSchema = slices.Clone(o.AlbumAttributesSchema)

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
	if err := o.normalizeRatingEmojis(); err != nil {
		return err
	}

	if err := o.normalizeViewerDisplays(); err != nil {
		return err
	}

	if err := o.normalizeSidecarFiles(); err != nil {
		return err
	}

	if err := o.normalizeMergePaths(); err != nil {
		return err
	}

	return o.normalizeAttributesSchema()
}

// normalizeSidecarFiles checks each pattern is a glob for a file name.
func (o *AppOptions) normalizeSidecarFiles() error {
	if o.SidecarFiles == nil {
		return nil
	}

	out := []string{}

	for _, p := range *o.SidecarFiles {
		p = strings.TrimSpace(p)
		if p == "" || slices.Contains(out, p) {
			continue
		}

		if _, err := path.Match(p, ""); err != nil || strings.Contains(p, "/") || len(p) > maxSidecarPatternLen {
			return fmt.Errorf("%w: sidecar pattern %q must be a file name pattern such as *.txt", ErrInvalidAppOptions, p)
		}

		out = append(out, p)
	}

	if len(out) > maxSidecarPatterns {
		return fmt.Errorf("%w: at most %d sidecar patterns", ErrInvalidAppOptions, maxSidecarPatterns)
	}

	o.SidecarFiles = &out

	return nil
}

// normalizeMergePaths drops empty segments and repeats, case ignored, the
// way a path filter matches. A path of one segment is refused: that is the
// library root, and merging it would make the whole library one album.
func (o *AppOptions) normalizeMergePaths() error {
	out := make([]string, 0, len(o.AlbumMergePaths))
	seen := map[string]bool{}

	for _, p := range o.AlbumMergePaths {
		segs := strings.FieldsFunc(strings.TrimSpace(p), func(r rune) bool { return r == '/' })
		p = strings.Join(segs, "/")
		if p == "" || seen[strings.ToLower(p)] {
			continue
		}

		if len(p) > maxMergePathLen {
			return fmt.Errorf("%w: merge path %q is too long", ErrInvalidAppOptions, p)
		}

		if len(segs) < 2 {
			return fmt.Errorf("%w: merge path %q must name a folder below the library root, root included (Media/Comics/Series)",
				ErrInvalidAppOptions, p)
		}

		seen[strings.ToLower(p)] = true
		out = append(out, p)
	}

	if len(out) > maxMergePaths {
		return fmt.Errorf("%w: at most %d merge paths", ErrInvalidAppOptions, maxMergePaths)
	}

	o.AlbumMergePaths = out

	return nil
}

func (o *AppOptions) normalizeRatingEmojis() error {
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

// normalizeViewerDisplays checks each entry names a plugin renderer (not a
// built-in display), drops repeats and labels the unlabeled with their id.
func (o *AppOptions) normalizeViewerDisplays() error {
	out := make([]DisplaySpec, 0, len(o.ViewerDisplays))
	seen := map[AlbumDisplay]bool{}

	for _, d := range o.ViewerDisplays {
		d, err := checkViewerDisplay(d)
		if err != nil {
			return err
		}

		if seen[d.Value] {
			continue
		}

		seen[d.Value] = true
		out = append(out, d)
	}

	if len(out) > maxViewerDisplays {
		return fmt.Errorf("%w: at most %d viewer displays", ErrInvalidAppOptions, maxViewerDisplays)
	}

	o.ViewerDisplays = out

	return nil
}

func checkViewerDisplay(d DisplaySpec) (DisplaySpec, error) {
	v, err := ParseAlbumDisplay(string(d.Value))
	if err != nil {
		return d, fmt.Errorf("%w: viewer display: %w", ErrInvalidAppOptions, err)
	}

	if v == AlbumDisplayAuto || v == AlbumDisplayGrid || v == AlbumDisplayReader {
		return d, fmt.Errorf("%w: viewer display %q is built in", ErrInvalidAppOptions, d.Value)
	}

	d.Value = v
	d.Label = strings.TrimSpace(d.Label)
	d.Help = strings.TrimSpace(d.Help)

	if d.Label == "" {
		d.Label = string(v)
	}

	if len(d.Label) > maxDisplayLabelLen || len(d.Help) > maxDisplayHelpLen {
		return d, fmt.Errorf("%w: viewer display %q: label at most %d bytes, help at most %d",
			ErrInvalidAppOptions, v, maxDisplayLabelLen, maxDisplayHelpLen)
	}

	return d, nil
}

// normalizeAttributesSchema accepts a JSON object, stored compact; null or
// {} clears it.
func (o *AppOptions) normalizeAttributesSchema() error {
	raw := bytes.TrimSpace(o.AlbumAttributesSchema)
	if len(raw) == 0 || string(raw) == jsonNull {
		o.AlbumAttributesSchema = nil

		return nil
	}

	if len(raw) > maxAttributeSchemaSz {
		return fmt.Errorf("%w: the attributes schema is over %d KiB", ErrInvalidAppOptions, maxAttributeSchemaSz>>10)
	}

	var schema map[string]json.RawMessage
	if err := json.Unmarshal(raw, &schema); err != nil {
		return fmt.Errorf("%w: the attributes schema must be a JSON object", ErrInvalidAppOptions)
	}

	if len(schema) == 0 {
		o.AlbumAttributesSchema = nil

		return nil
	}

	var compact bytes.Buffer
	if err := json.Compact(&compact, raw); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidAppOptions, err)
	}

	o.AlbumAttributesSchema = compact.Bytes()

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
