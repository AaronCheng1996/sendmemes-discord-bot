package entity

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"
)

// EventType names something that happened which a client outside the bot may
// want to hear about: a webhook it subscribed, or a feed it polls.
type EventType string

const (
	EventAlbumCreated       EventType = "album.created"
	EventAlbumFilesAdded    EventType = "album.files_added"
	EventAlbumFilesRemoved  EventType = "album.files_removed"
	EventAlbumFilesReplaced EventType = "album.files_replaced"
	EventAlbumRenamed       EventType = "album.renamed"
	EventAlbumMissing       EventType = "album.missing"
	EventAlbumUpdated       EventType = "album.updated"
	EventAlbumDeleted       EventType = "album.deleted"
	EventAlbumRated         EventType = "album.rated"
	EventDeliverySent       EventType = "delivery.sent"
	EventSyncFinished       EventType = "sync.finished"
	EventRunFinished        EventType = "run.finished"
	EventAlertRaised        EventType = "alert.raised"
	EventAlertRecovered     EventType = "alert.recovered"
	EventWebhookPing        EventType = "webhook.ping"
)

// EventSpec describes one event type.
type EventSpec struct {
	Type EventType `json:"type"`
	Help string    `json:"help"`
	// Viewer is set for the types the viewer's feed carries: what changes the
	// library as sendmemes-web shows it, and nothing about delivery or alerts.
	Viewer bool `json:"viewer"`
}

// EventTypes lists every event type.
func EventTypes() []EventSpec {
	return []EventSpec{
		{Type: EventAlbumCreated, Help: "A sync found a new album", Viewer: true},
		{Type: EventAlbumFilesAdded, Help: "A sync found new files in an album", Viewer: true},
		{Type: EventAlbumFilesRemoved, Help: "A sync no longer finds some of an album's files", Viewer: true},
		{Type: EventAlbumFilesReplaced, Help: "A sync found some of an album's files replaced by files of the same name in another format", Viewer: true},
		{Type: EventAlbumRenamed, Help: "A sync followed an album's folder to a new name", Viewer: true},
		{Type: EventAlbumMissing, Help: "A sync no longer finds an album's folder", Viewer: true},
		{Type: EventAlbumUpdated, Help: "An album's settings were changed on the dashboard, or a sync changed its sidecar files", Viewer: true},
		{Type: EventAlbumDeleted, Help: "An album was deleted on the dashboard", Viewer: true},
		{Type: EventAlbumRated, Help: "Someone rated an album: a counted reaction in Discord, or a like on the viewer"},
		{Type: EventDeliverySent, Help: "A scheduled post or a digest reached Discord"},
		{Type: EventSyncFinished, Help: "A sync of the media library finished", Viewer: true},
		{Type: EventRunFinished, Help: "A task run (a send, a sync, an external client's run) finished"},
		{Type: EventAlertRaised, Help: "Something failed and an operator alert was raised"},
		{Type: EventAlertRecovered, Help: "Something that failed works again"},
		{Type: EventWebhookPing, Help: "A test delivery from the dashboard"},
	}
}

// LookupEvent returns the spec of typ.
func LookupEvent(typ EventType) (EventSpec, bool) {
	types := EventTypes()

	i := slices.IndexFunc(types, func(s EventSpec) bool { return s.Type == typ })
	if i < 0 {
		return EventSpec{}, false
	}

	return types[i], true
}

// ViewerEventTypes lists the types the viewer's feed carries.
func ViewerEventTypes() []EventType {
	var out []EventType

	for _, s := range EventTypes() {
		if s.Viewer {
			out = append(out, s.Type)
		}
	}

	return out
}

// ErrInvalidEventType is returned for an event type that does not exist.
var ErrInvalidEventType = errors.New("invalid event type")

// ParseEventTypes validates and dedupes a list of event types, keeping the
// table's order. An empty list is valid: it means every type.
func ParseEventTypes(in []string) ([]EventType, error) {
	want := map[EventType]bool{}

	for _, s := range in {
		if s = strings.TrimSpace(s); s != "" {
			want[EventType(s)] = true
		}
	}

	out := make([]EventType, 0, len(want))

	for _, spec := range EventTypes() {
		if want[spec.Type] {
			out = append(out, spec.Type)
			delete(want, spec.Type)
		}
	}

	for t := range want {
		return nil, fmt.Errorf("%w: %q", ErrInvalidEventType, t)
	}

	return out, nil
}

// Event is one thing that happened, as kept in the outbox. IDs only grow, so
// a client that remembers the last one it saw asks for what came after.
type Event struct {
	ID        int64           `json:"id"`
	Type      EventType       `json:"type"`
	Data      json.RawMessage `json:"data"`
	CreatedAt time.Time       `json:"created_at"`
}

// AlbumEventData is the payload of the album.* events.
type AlbumEventData struct {
	AlbumID   int    `json:"album_id"`
	AlbumName string `json:"album_name"`
	// The rest is set by the sync events it came from.
	NewImages     int      `json:"new_images,omitempty"`
	NewVideos     int      `json:"new_videos,omitempty"`
	RemovedImages int      `json:"removed_images,omitempty"`
	RemovedVideos int      `json:"removed_videos,omitempty"`
	PreviousName  string   `json:"previous_name,omitempty"`
	FileNames     []string `json:"file_names,omitempty"`
	// Via is where an album.rated came from: RatedViaDiscord or RatedViaViewer.
	Via string `json:"via,omitempty"`
}

// Where a rating came from, in album.rated.
const (
	RatedViaDiscord = "discord"
	RatedViaViewer  = "viewer"
)

// DeliveryEventData is what delivery.sent says about a finished run, or false
// when the run delivered nothing: it failed, or it is not a kind that posts.
func DeliveryEventData(run *TaskRun) (map[string]any, bool) {
	if run.Status != TaskRunSucceeded || (run.Source != TaskRunSourceScheduledSend && run.Source != TaskRunSourceDigest) {
		return nil, false
	}

	out := map[string]any{"run_id": run.ID, "source": run.Source, "task": run.Task, "summary": run.Summary}

	// The run detail fields worth carrying over; the rest is bookkeeping.
	for _, k := range []string{"rule_id", "channel_id", "message_id", "album_id", "album_name", "send_mode"} {
		if v, ok := run.Detail[k]; ok {
			out[k] = v
		}
	}

	return out, true
}

// SyncEventType maps a recorded sync event onto the event clients hear.
func SyncEventType(syncEventType string) (EventType, bool) {
	switch syncEventType {
	case SyncEventAlbumCreated:
		return EventAlbumCreated, true
	case SyncEventFilesAdded:
		return EventAlbumFilesAdded, true
	case SyncEventFilesRemoved:
		return EventAlbumFilesRemoved, true
	case SyncEventFilesReplaced:
		return EventAlbumFilesReplaced, true
	case SyncEventAlbumRenamed:
		return EventAlbumRenamed, true
	case SyncEventAlbumMissing:
		return EventAlbumMissing, true
	default:
		return "", false
	}
}

// Webhook is an outside URL the bot posts events to.
type Webhook struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	URL  string `json:"url"`
	// Secret signs every delivery. It is sent back only when it is made.
	Secret string `json:"-"`
	// EventTypes are the types it receives; empty means every type.
	EventTypes []EventType `json:"event_types"`
	Enabled    bool        `json:"enabled"`
	// Cursor is the id of the last event delivered (or passed over): the
	// next delivery starts after it.
	Cursor int64 `json:"cursor"`
	// Failures counts the failed attempts in a row; NextAttemptAt is when
	// the next one is due after them.
	Failures        int        `json:"failures"`
	NextAttemptAt   *time.Time `json:"next_attempt_at,omitempty"`
	LastStatus      int        `json:"last_status,omitempty"`
	LastError       string     `json:"last_error,omitempty"`
	LastDeliveredAt *time.Time `json:"last_delivered_at,omitempty"`
	CreatedAt       time.Time  `json:"created_at"`
	UpdatedAt       time.Time  `json:"updated_at"`
}

// Wants reports whether the webhook receives typ.
func (w *Webhook) Wants(typ EventType) bool {
	return len(w.EventTypes) == 0 || slices.Contains(w.EventTypes, typ)
}

// ErrInvalidWebhook is returned for a webhook that cannot be saved as asked.
var ErrInvalidWebhook = errors.New("invalid webhook")

// WebhookInput is what the dashboard sets on a webhook. On an update, a nil
// field keeps the webhook's own.
type WebhookInput struct {
	Name       *string
	URL        *string
	EventTypes []string // nil keeps; empty means every type
	Enabled    *bool
}

// maxWebhookNameLen bounds a webhook's name.
const maxWebhookNameLen = 100

// Apply lays in over w, validating as it goes.
func (in *WebhookInput) Apply(w *Webhook) error {
	if in.Name != nil {
		w.Name = strings.TrimSpace(*in.Name)
	}

	if in.URL != nil {
		w.URL = strings.TrimSpace(*in.URL)
	}

	if in.EventTypes != nil {
		types, err := ParseEventTypes(in.EventTypes)
		if err != nil {
			return fmt.Errorf("%w: %w", ErrInvalidWebhook, err)
		}

		w.EventTypes = types
	}

	if in.Enabled != nil {
		w.Enabled = *in.Enabled
	}

	return w.validate()
}

// validate checks the fields a webhook cannot be saved without.
func (w *Webhook) validate() error {
	if w.Name == "" || len(w.Name) > maxWebhookNameLen {
		return fmt.Errorf("%w: a name of 1 to %d characters is required", ErrInvalidWebhook, maxWebhookNameLen)
	}

	u, err := url.Parse(w.URL)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return fmt.Errorf("%w: the url must be an absolute http or https URL", ErrInvalidWebhook)
	}

	return nil
}

// webhookSecretPrefix marks a webhook signing secret.
const webhookSecretPrefix = "whsec_"

// NewWebhookSecret makes a fresh signing secret.
func NewWebhookSecret() (string, error) {
	secret, _, _, err := NewAPIKeySecret()
	if err != nil {
		return "", err
	}

	return webhookSecretPrefix + strings.TrimPrefix(secret, apiKeyPrefix), nil
}
