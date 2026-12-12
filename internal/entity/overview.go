package entity

import "time"

// States of a TodayItem.
const (
	// TodayDone is a send that went out.
	TodayDone = "done"
	// TodayFailed is a send whose run ended in an error.
	TodayFailed = "failed"
	// TodayRunning is a send whose run is still open. The bot records its own
	// sends once they finish, so this only shows for a run reported that way.
	TodayRunning = "running"
	// TodayUpcoming is a fire time still to come.
	TodayUpcoming = "upcoming"
)

// Overview is the dashboard's landing page in one response: what posts
// today, what recently failed, and a compact read on health and the library.
// Every list is empty rather than nil, so it always serializes as a list.
type Overview struct {
	GeneratedAt time.Time `json:"generated_at"`
	// TZ is the zone "today" and the daily series are counted in.
	TZ string `json:"tz"`

	// Today lists today's sends oldest first: the ones that ran, then the
	// fire times still to come before midnight in TZ.
	Today []TodayItem `json:"today"`
	// TodayEarlier counts sends that ran today but are left out of Today,
	// the oldest ones; TodayMore the fire times past Today's cap.
	TodayEarlier int `json:"today_earlier"`
	TodayMore    int `json:"today_more"`
	// NextAfterToday is the first fire time from midnight on, or nil when no
	// enabled rule fires on a schedule.
	NextAfterToday *TodayItem `json:"next_after_today"`
	// NextLikely is the most likely albums for the soonest upcoming
	// scheduled send, most likely first; RuleID says whose send that is.
	NextLikely []LikelyAlbum `json:"next_likely"`

	// Failures are the newest failed runs of the last seven days, from any
	// source. Failed24h and Failed7d count all of them.
	Failures  []RunFailure `json:"failures"`
	Failed24h int          `json:"failed_24h"`
	Failed7d  int          `json:"failed_7d"`

	Health  OverviewHealth  `json:"health"`
	Library OverviewLibrary `json:"library"`
	// Daily is the last seven days, oldest first, ending today in TZ.
	Daily []OverviewDay `json:"daily"`
	// RecentEvents are the newest sync events.
	RecentEvents []SyncEvent `json:"recent_events"`
}

// TodayItem is one send on the today timeline: a run that happened, or a fire
// time still to come.
type TodayItem struct {
	At time.Time `json:"at"`
	// State is one of the Today* constants.
	State string `json:"state"`
	// RuleID is 0 when a run cannot be matched to a rule, such as a manual
	// send to a channel no rule owns.
	RuleID   int64  `json:"rule_id"`
	RuleName string `json:"rule_name"`
	// TriggerType is TriggerScheduled or TriggerDigest.
	TriggerType string `json:"trigger_type"`
	ChannelID   string `json:"channel_id"`
	// AlbumName is the album a scheduled send picked, for a run that got as
	// far as picking one.
	AlbumName string `json:"album_name,omitempty"`
	// RunID and Summary come from the run, so they are empty while upcoming.
	RunID   int64  `json:"run_id,omitempty"`
	Summary string `json:"summary,omitempty"`
}

// LikelyAlbum is one album a rule's next draw could pick, with its chance.
type LikelyAlbum struct {
	RuleID int64 `json:"rule_id"`
	DrawCandidate
}

// RunFailure is a failed run, as much of it as a list of problems needs.
type RunFailure struct {
	ID        int64     `json:"id"`
	Source    string    `json:"source"`
	Task      string    `json:"task"`
	Summary   string    `json:"summary"`
	Error     string    `json:"error"`
	StartedAt time.Time `json:"started_at"`
}

// OverviewHealth is whether the moving parts are working.
type OverviewHealth struct {
	DatabaseStatus   string `json:"database_status"`
	DiscordConnected bool   `json:"discord_connected"`
	DiscordUser      string `json:"discord_user"`
	// LastSyncAt is when the newest sync run finished, or the newest sync
	// event when the run log has no sync. LastSyncStatus is that run's
	// status, empty when it came from an event.
	LastSyncAt     *time.Time `json:"last_sync_at"`
	LastSyncStatus string     `json:"last_sync_status"`
	SyncInterval   string     `json:"sync_interval"`
	// AlertsEnabled is the alert switch; AlertsChannelSet whether a channel
	// is in force. Alerts reach someone only with both.
	AlertsEnabled    bool `json:"alerts_enabled"`
	AlertsChannelSet bool `json:"alerts_channel_set"`
}

// OverviewLibrary sizes the library. Every count covers live content only.
type OverviewLibrary struct {
	Albums int `json:"albums"`
	Images int `json:"images"`
	Videos int `json:"videos"`
	// NewToday counts the files that arrived today in the overview's zone
	// and are still there.
	NewToday int `json:"new_today"`
}

// OverviewDay is one day of the overview's activity chart.
type OverviewDay struct {
	// Date is YYYY-MM-DD in the overview's zone.
	Date string `json:"date"`
	// ScheduledSends counts scheduled sends that succeeded.
	ScheduledSends int `json:"scheduled_sends"`
	// NewFiles counts files that arrived that day and are still there.
	NewFiles int `json:"new_files"`
	// FailedRuns counts failed runs from any source.
	FailedRuns int `json:"failed_runs"`
}
