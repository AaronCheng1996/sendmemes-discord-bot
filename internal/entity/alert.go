package entity

import (
	"errors"
	"time"
)

// ErrInvalidAlertChannel rejects a channel id that cannot be a Discord one.
var ErrInvalidAlertChannel = errors.New("channel_id must be a Discord channel id (digits only) or empty")

// Where the alert channel in force comes from.
const (
	// AlertSourceSettings means the channel stored from the dashboard.
	AlertSourceSettings = "settings"
	// AlertSourceEnv means DISCORD_ALERT_CHANNEL_ID, used while none is stored.
	AlertSourceEnv = "env"
	// AlertSourceNone means there is no channel, so alerts go nowhere.
	AlertSourceNone = "none"
)

// AlertSettings is what GET /v1/admin/alert-settings reports.
type AlertSettings struct {
	// Enabled switches alerts off without forgetting the channel. It defaults
	// to true: an operator who set a channel wants alerts.
	Enabled bool `json:"enabled"`
	// ChannelID is the stored channel, empty when the env var is in force.
	ChannelID string `json:"channel_id"`
	// Source says which channel is in force: settings, env, or none.
	Source string `json:"source"`
	// EnvChannelID is DISCORD_ALERT_CHANNEL_ID, shown so the dashboard can say
	// what clearing the stored channel falls back to.
	EnvChannelID string `json:"env_channel_id"`
	// EffectiveChannelID is the channel alerts actually go to, empty for none.
	EffectiveChannelID string `json:"effective_channel_id"`
}

// Kinds of alert message.
const (
	AlertFailure   = "failure"
	AlertRecovered = "recovered"
	AlertTest      = "test"
)

// Alert is one message for the alert channel: something failed, something
// that had failed works again, or a test.
type Alert struct {
	Kind string
	// Source and Task name what failed, the same pair a task run carries:
	// ("sync", "scheduled"), ("backup", "daily"), ("pcloud", "auth").
	Source string
	Task   string
	// Summary is the one-line description; Error the failure text, if any.
	Summary string
	Error   string
	// At is when it happened. Since is when the failure began, for a
	// recovery.
	At    time.Time
	Since time.Time
	// Failures counts the failures behind a recovery; Suppressed the repeats
	// of a failure that were not posted because of the throttle.
	Failures   int
	Suppressed int
	// RunID links the task run that failed, when there is one.
	RunID int64
	// Throttle is how long repeats of a failure stay quiet after it.
	Throttle time.Duration
}
