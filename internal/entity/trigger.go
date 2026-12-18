package entity

import "slices"

// TriggerSpec describes one delivery-rule trigger type: what fires it, and
// which of a rule's fields mean anything for it. What a rule of the type
// actually posts is spread over the scheduler, the sync notifier and the
// catalog; this table is what validation, the dashboard and Discord's command
// options read instead of naming the types.
type TriggerSpec struct {
	Type  string `json:"type"`
	Label string `json:"label"`
	// Help says what a rule of this type does, in a line.
	Help string `json:"help"`
	// FiresOnSchedule is set for the types that run off send_interval. Those
	// need a valid interval and get a computed next run.
	FiresOnSchedule bool `json:"fires_on_schedule"`
	// SyncEvent is the sync event type that fires a rule of this type, or ""
	// when no sync event does.
	SyncEvent string `json:"sync_event,omitempty"`
	// UsesSendMode is set for the types that post albums in a send mode, and
	// so may override it.
	UsesSendMode bool `json:"uses_send_mode"`
	// UsesHistory is set when history_size means anything.
	UsesHistory bool `json:"uses_history"`
	// UsesSelection is set when the rule draws albums, so selection matters.
	UsesSelection bool `json:"uses_selection"`
	// NeedsForum is set when the rule's channel must be a forum or media
	// channel.
	NeedsForum bool `json:"needs_forum"`
	// Tokens names the caption placeholder context a rule of this type
	// renders with (see CaptionContexts).
	Tokens string `json:"tokens"`
}

// triggers lists every trigger type in the order the dashboard offers them.
func triggers() []TriggerSpec {
	return []TriggerSpec{
		{
			Type: TriggerScheduled, Label: "Scheduled", Help: "Posts an album from the library on a timer.",
			FiresOnSchedule: true, UsesSendMode: true, UsesHistory: true, UsesSelection: true,
			Tokens: CaptionContextScheduled,
		},
		{
			Type: TriggerDigest, Label: "Digest", Help: "Posts a recap of what arrived since the last one.",
			FiresOnSchedule: true, Tokens: CaptionContextDigest,
		},
		{
			Type: TriggerNewAlbum, Label: "New album", Help: "Announces each album a sync discovers.",
			SyncEvent: SyncEventAlbumCreated, Tokens: CaptionContextDiscovery,
		},
		{
			Type: TriggerNewFiles, Label: "New files", Help: "Posts the files a sync adds to an existing album.",
			SyncEvent: SyncEventFilesAdded, Tokens: CaptionContextDiscovery,
		},
		{
			Type: TriggerCatalog, Label: "Album catalog", Help: "Keeps one forum post per album and adds its new files to it.",
			UsesSendMode: true, NeedsForum: true, Tokens: CaptionContextScheduled,
		},
	}
}

// Triggers returns every trigger type, in the order they are offered.
func Triggers() []TriggerSpec { return triggers() }

// LookupTrigger returns the spec for trigger type t.
func LookupTrigger(t string) (TriggerSpec, bool) {
	ts := triggers()

	i := slices.IndexFunc(ts, func(s TriggerSpec) bool { return s.Type == t })
	if i < 0 {
		return TriggerSpec{}, false
	}

	return ts[i], true
}

// triggerNames lists the types' names, for error messages.
func triggerNames() []string {
	ts := triggers()

	out := make([]string, len(ts))
	for i, t := range ts {
		out[i] = t.Type
	}

	return out
}
