package request

import (
	"encoding/json"
	"time"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
)

// AlbumCreate is the create body for an album, and AlbumUpdate (the same
// shape) the update body. Display and Attributes are optional: left out, a new
// album takes the defaults (auto, none) and an updated one keeps its own.
type AlbumCreate struct {
	Name           string `json:"name" validate:"required"`
	SendMode       string `json:"send_mode"`
	SendConfigJSON string `json:"send_config_json"`
	// Display is how sendmemes-web presents the album: "" or "auto", "grid",
	// "reader", or a viewer plugin's renderer id.
	Display *string `json:"display"`
	// Attributes is a JSON object for the viewer and plugins; null clears it.
	Attributes json.RawMessage `json:"attributes"`
}

type AlbumUpdate = AlbumCreate

// Edit converts the body for the admin use case.
func (b *AlbumCreate) Edit() entity.AlbumEdit {
	e := entity.AlbumEdit{
		Name:           b.Name,
		SendMode:       entity.AlbumSendMode(b.SendMode),
		SendConfigJSON: b.SendConfigJSON,
		Attributes:     b.Attributes,
	}
	if b.Display != nil {
		d := entity.AlbumDisplay(*b.Display)
		e.Display = &d
	}
	return e
}

type ImageCreate struct {
	URL     string `json:"url" validate:"required"`
	Source  string `json:"source"`
	GuildID string `json:"guild_id"`
	AlbumID int    `json:"album_id"`
	FileID  int64  `json:"file_id"`
}

type ImageUpdate struct {
	URL     string `json:"url" validate:"required"`
	Source  string `json:"source"`
	GuildID string `json:"guild_id"`
	AlbumID int    `json:"album_id"`
	FileID  int64  `json:"file_id"`
}

// DeliveryRuleWrite is the create/update body for a delivery rule. Enabled is a
// pointer so an omitted value defaults to true on create instead of false.
type DeliveryRuleWrite struct {
	Name         string `json:"name"`
	GuildID      string `json:"guild_id"`
	TriggerType  string `json:"trigger_type" validate:"required"`
	ChannelID    string `json:"channel_id" validate:"required"`
	SendInterval string `json:"send_interval"`
	HistorySize  int    `json:"history_size"`
	Enabled      *bool  `json:"enabled"`
	// MessageStyle overrides presentation for this rule. Unset fields inherit
	// the app defaults rather than clearing them.
	MessageStyle entity.MessageStyle `json:"message_style"`
	// AlbumFilter narrows the rule to part of the library by folder path. Omit
	// it, or send an empty object, to cover every album.
	AlbumFilter entity.AlbumPathFilter `json:"album_filter"`
	// Selection weighs a scheduled draw: "uniform" (the default when omitted
	// or empty) or "rating". Anything else is rejected.
	Selection string `json:"selection"`
	// SendMode overrides each album's own send mode on a scheduled or catalog
	// rule: Random, Order, Single, Video or Custom (Video is refused on a
	// catalog). Omit it, or send "", to let every album post in its own mode.
	// Other triggers ignore it.
	SendMode string `json:"send_mode"`
}

// AlbumBatchUpdate changes several albums at once. Fields left out keep each
// album's own value.
type AlbumBatchUpdate struct {
	IDs []int `json:"ids" validate:"required,min=1,max=500"`
	// SendMode sets every album's send mode; "" keeps each one's own.
	SendMode string `json:"send_mode"`
	// Config is laid over each album's send config: a field present replaces
	// it, a field absent keeps it, and null resets an inherit-able field.
	Config json.RawMessage `json:"config"`
	// Display sets every album's display; left out, each keeps its own.
	Display *string `json:"display"`
	// Attributes is laid over each album's attributes one top-level key at a
	// time: a key present replaces it, a key set to null removes it.
	Attributes json.RawMessage `json:"attributes"`
}

// SyncSettingsPut updates the global sync cadence.
type SyncSettingsPut struct {
	SyncInterval string `json:"sync_interval" validate:"required"`
}

// IngestKeyPut replaces the credential guarding POST /v1/runs. An empty key
// clears the stored one, falling back to the INGEST_API_KEY env value.
type IngestKeyPut struct {
	IngestAPIKey string `json:"ingest_api_key"`
}

// MessageDefaultsPut sets the app-wide message presentation defaults — the
// bottom layer that delivery rules and albums override.
type MessageDefaultsPut struct {
	MessageStyle entity.MessageStyle `json:"message_style"`
}

// RuleTest previews a delivery rule; album_id 0 picks a random album.
type RuleTest struct {
	AlbumID int `json:"album_id"`
}

// ScheduleTriggerNow sends a random album now; empty channel_id falls back to
// the first enabled scheduled rule.
type ScheduleTriggerNow struct {
	ChannelID string `json:"channel_id"`
}

// AlbumSendTest triggers a one-off preview send for the album in the URL path.
type AlbumSendTest struct {
	ChannelID string `json:"channel_id"`
}

// TaskRunCreate reports one execution to the run log. A terminal status
// ("succeeded" / "failed") records a finished run in a single call; "running"
// opens a row for TaskRunComplete to close. Timestamps default to now.
type TaskRunCreate struct {
	Source     string         `json:"source" validate:"required"`
	Task       string         `json:"task"`
	Status     string         `json:"status" validate:"required"`
	StartedAt  *time.Time     `json:"started_at"`
	FinishedAt *time.Time     `json:"finished_at"`
	Summary    string         `json:"summary"`
	Detail     map[string]any `json:"detail"`
	Error      string         `json:"error"`
}

// TaskRunComplete closes a run that was opened with status "running".
type TaskRunComplete struct {
	Status     string         `json:"status" validate:"required"`
	FinishedAt *time.Time     `json:"finished_at"`
	Summary    string         `json:"summary"`
	Detail     map[string]any `json:"detail"`
	Error      string         `json:"error"`
}

// AlertSettingsPut updates the operator-alert settings. A field left out keeps
// its value; channel_id "" clears the stored channel, falling back to the
// DISCORD_ALERT_CHANNEL_ID env value.
type AlertSettingsPut struct {
	Enabled   *bool   `json:"enabled"`
	ChannelID *string `json:"channel_id"`
}

// APIKeyCreate makes a per-client API key.
type APIKeyCreate struct {
	Name   string   `json:"name"`
	Scopes []string `json:"scopes"`
}

// WebhookWrite creates or changes a webhook. On a change, a field left out
// keeps the webhook's own; event_types [] means every type.
type WebhookWrite struct {
	Name         *string  `json:"name"`
	URL          *string  `json:"url"`
	EventTypes   []string `json:"event_types"`
	Enabled      *bool    `json:"enabled"`
	RotateSecret bool     `json:"rotate_secret"`
}

// Input converts the body for the webhooks use case.
func (b *WebhookWrite) Input() entity.WebhookInput {
	return entity.WebhookInput{Name: b.Name, URL: b.URL, EventTypes: b.EventTypes, Enabled: b.Enabled}
}

// CustomCommandWrite creates or changes a custom Discord command. On a
// change, a field left out keeps the command's own.
type CustomCommandWrite struct {
	Name          *string `json:"name"`
	Description   *string `json:"description"`
	URL           *string `json:"url"`
	Input         *string `json:"input"`
	InputRequired *bool   `json:"input_required"`
	Manage        *bool   `json:"manage"`
	Enabled       *bool   `json:"enabled"`
	RotateSecret  bool    `json:"rotate_secret"`
}

// ToInput converts the body for the custom commands use case. (Input is
// taken by a field.)
func (b *CustomCommandWrite) ToInput() entity.CustomCommandInput {
	return entity.CustomCommandInput{
		Name: b.Name, Description: b.Description, URL: b.URL, Input: b.Input,
		InputRequired: b.InputRequired, Manage: b.Manage, Enabled: b.Enabled,
	}
}
