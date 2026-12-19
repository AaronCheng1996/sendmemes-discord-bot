package entity

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Annotation statuses: a worker either annotated the file or failed to.
const (
	AnnotationDone   = "done"
	AnnotationFailed = "failed"
)

// AnnotationMaxAttempts is how often a failed file is offered to a worker
// again before it is left alone until a reset.
const AnnotationMaxAttempts = 3

const (
	maxAnnotationDataBytes = 64 << 10
	maxAnnotationTextLen   = 8000
	maxAnnotationWorkerLen = 100
	maxAnnotationErrorLen  = 1000
)

// ErrInvalidAnnotation is a result or a kind that cannot be stored.
var ErrInvalidAnnotation = errors.New("invalid annotation")

// ErrAnnotationNotFound is a file no worker may annotate: unknown, retired,
// or from a source the bot cannot read.
var ErrAnnotationNotFound = errors.New("file not found")

// Annotation is what one worker found on one file. Kind names the worker's
// subject; Data is its own JSON, stored and handed on, never read by the bot.
// Text, when set, is searchable as a picture's own text is.
type Annotation struct {
	ImageID   int             `json:"image_id"`
	Kind      string          `json:"kind"`
	Status    string          `json:"status"`
	Data      json.RawMessage `json:"data"`
	Text      string          `json:"text,omitempty"`
	Worker    string          `json:"worker,omitempty"`
	Attempts  int             `json:"attempts"`
	Error     string          `json:"error,omitempty"`
	CreatedAt time.Time       `json:"created_at"`
	UpdatedAt time.Time       `json:"updated_at"`
}

// ParseAnnotationKind validates a kind: short, lower case, safe in a URL,
// spelled like a renderer id.
func ParseAnnotationKind(s string) (string, error) {
	k := strings.ToLower(strings.TrimSpace(s))
	if !displayIDPattern.MatchString(k) {
		return "", fmt.Errorf("%w: kind %q (want a-z, 0-9, '.', '_' and '-', up to 64)", ErrInvalidAnnotation, s)
	}

	return k, nil
}

// Normalize checks a worker's result and trims it to size. A failed result
// keeps no data and no text.
func (a *Annotation) Normalize() error {
	kind, err := ParseAnnotationKind(a.Kind)
	if err != nil {
		return err
	}

	a.Kind = kind
	a.Status = strings.ToLower(strings.TrimSpace(a.Status))

	switch a.Status {
	case AnnotationDone:
		if derr := a.normalizeData(); derr != nil {
			return derr
		}
	case AnnotationFailed:
		a.Data, a.Text = json.RawMessage(emptyAttributes), ""
	default:
		return fmt.Errorf("%w: status %q (want done or failed)", ErrInvalidAnnotation, a.Status)
	}

	a.Text = truncate(strings.TrimSpace(a.Text), maxAnnotationTextLen)
	a.Worker = truncate(strings.TrimSpace(a.Worker), maxAnnotationWorkerLen)
	a.Error = truncate(strings.TrimSpace(a.Error), maxAnnotationErrorLen)

	return nil
}

// normalizeData checks Data is a JSON object of reasonable size; none at all
// is an empty one.
func (a *Annotation) normalizeData() error {
	raw := bytes.TrimSpace(a.Data)
	if len(raw) == 0 || string(raw) == jsonNull {
		a.Data = json.RawMessage(emptyAttributes)
		return nil
	}

	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil || obj == nil {
		return fmt.Errorf("%w: data must be a JSON object", ErrInvalidAnnotation)
	}

	var buf bytes.Buffer
	if err := json.Compact(&buf, raw); err != nil {
		return fmt.Errorf("%w: data: %w", ErrInvalidAnnotation, err)
	}

	if buf.Len() > maxAnnotationDataBytes {
		return fmt.Errorf("%w: data is over %d KiB", ErrInvalidAnnotation, maxAnnotationDataBytes>>10)
	}

	a.Data = buf.Bytes()

	return nil
}

// SearchText is what the viewer's search matches against.
func (a *Annotation) SearchText() string { return NormalizeSearchText(a.Text) }

// PendingAnnotation is one file a worker has yet to annotate.
type PendingAnnotation struct {
	ImageID   int    `json:"image_id"`
	AlbumID   int    `json:"album_id,omitempty"`
	AlbumName string `json:"album_name,omitempty"`
	Name      string `json:"name"`
	Kind      string `json:"media_kind"`
	Size      int64  `json:"size"`
}

// AnnotationKindStatus is how far the workers of one kind have got.
type AnnotationKindStatus struct {
	Kind      string     `json:"kind"`
	Done      int        `json:"done"`
	Failed    int        `json:"failed"`
	GivenUp   int        `json:"given_up"`
	UpdatedAt *time.Time `json:"updated_at,omitempty"`
}
