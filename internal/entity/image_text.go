package entity

import (
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
)

// Image text statuses. A picture without any text is "done" with empty text:
// it was read, there was nothing to find, and it is not read again.
const (
	ImageTextDone   = "done"
	ImageTextFailed = "failed"
)

// TaskRunSourceImageText is the run-log source the OCR sidecar reports under.
const TaskRunSourceImageText = "image_text"

// ImageTextMaxAttempts is how many times a failing image is tried before the
// reader leaves it alone. Resetting the failed rows starts the count again.
const ImageTextMaxAttempts = 3

// ImageTextEngineManual names text a person typed on the dashboard.
const ImageTextEngineManual = "manual"

const (
	maxImageTextLen       = 20000
	maxImageTextEngineLen = 100
	maxImageTextErrorLen  = 1000

	// searchTextSeparator joins text and text_hant in search_text. It is not
	// whitespace, so normalising keeps it, and nobody types it, so a query can
	// never match across the join.
	searchTextSeparator = "\x1f"

	fullwidthFirst  = 0xFF01 // ！
	fullwidthLast   = 0xFF5E // ～
	fullwidthOffset = 0xFEE0 // distance from a full-width form to its ASCII twin
)

var (
	// ErrImageTextNotFound is returned for an image the reader cannot work on:
	// unknown, deleted, a video, or not from a managed media source.
	ErrImageTextNotFound = errors.New("image not found")
	// ErrInvalidImageText is returned for a malformed result.
	ErrInvalidImageText = errors.New("invalid image text")
)

// ImageText is what was read off one picture.
type ImageText struct {
	ImageID int    `json:"image_id"`
	Status  string `json:"status"`
	// Text is the words in reading order, one line per row of text.
	Text string `json:"text"`
	// TextHant is Text converted to Traditional Chinese when the picture is
	// in Simplified, so a search typed in Traditional still finds it. Empty
	// when the conversion changed nothing.
	TextHant  string    `json:"text_hant"`
	Engine    string    `json:"engine"`
	Attempts  int       `json:"attempts"`
	Error     string    `json:"error"`
	Edited    bool      `json:"edited"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Normalize validates a result before it is stored, trimming every field to
// its limit. A failed result carries no text.
func (t *ImageText) Normalize() error {
	t.Status = strings.ToLower(strings.TrimSpace(t.Status))
	switch t.Status {
	case ImageTextDone:
	case ImageTextFailed:
		t.Text, t.TextHant = "", ""
	default:
		return fmt.Errorf("%w: status %q (want done or failed)", ErrInvalidImageText, t.Status)
	}

	t.Text = truncate(strings.TrimSpace(t.Text), maxImageTextLen)
	t.TextHant = truncate(strings.TrimSpace(t.TextHant), maxImageTextLen)
	t.Engine = truncate(strings.TrimSpace(t.Engine), maxImageTextEngineLen)
	t.Error = truncate(strings.TrimSpace(t.Error), maxImageTextErrorLen)

	return nil
}

// SearchText is the string a search matches against: both renderings,
// normalised the way a query is.
func (t *ImageText) SearchText() string {
	if t.TextHant == "" {
		return NormalizeSearchText(t.Text)
	}

	return NormalizeSearchText(t.Text) + searchTextSeparator + NormalizeSearchText(t.TextHant)
}

// NormalizeSearchText folds text for matching: lower case, full-width Latin
// letters and digits turned into their ASCII forms, and every whitespace
// character dropped. OCR breaks lines and inserts spaces wherever it likes, so
// a phrase is only found reliably when neither side has any.
func NormalizeSearchText(s string) string {
	var b strings.Builder
	b.Grow(len(s))

	for _, r := range s {
		if unicode.IsSpace(r) {
			continue
		}

		if r >= fullwidthFirst && r <= fullwidthLast {
			r -= fullwidthOffset
		}

		b.WriteRune(unicode.ToLower(r))
	}

	return b.String()
}

// PendingImageText is one picture the reader has yet to read.
type PendingImageText struct {
	ImageID int    `json:"image_id"`
	Name    string `json:"name"`
}

// ImageTextStatus is how far the reader has got through the library.
type ImageTextStatus struct {
	// Images counts the live pictures the reader can work on.
	Images int `json:"images"`
	// Done counts pictures read, WithText those where it found anything.
	Done     int `json:"done"`
	WithText int `json:"with_text"`
	// Failed counts pictures that failed and will be tried again; GivenUp
	// those that failed ImageTextMaxAttempts times.
	Failed  int `json:"failed"`
	GivenUp int `json:"given_up"`
	Edited  int `json:"edited"`
	// Pending counts what the next passes will read: never tried, or failed
	// with attempts left.
	Pending int `json:"pending"`
	// LastRun is the reader's most recent run, nil before its first.
	LastRun *TaskRun `json:"last_run,omitempty"`
}

// ImageTextHit is one picture whose text matched a search.
type ImageTextHit struct {
	ImageID int    `json:"id"`
	AlbumID int    `json:"album_id"`
	Text    string `json:"text"`
}
