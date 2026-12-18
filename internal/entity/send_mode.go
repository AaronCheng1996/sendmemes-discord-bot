package entity

import "slices"

// SendModeSpec describes one album send mode: what it is called, what it
// posts, and the constraints the rest of the app checks without naming it.
// How a mode actually posts is the Discord controller's business (its
// deliverers table); everything else reads this table.
type SendModeSpec struct {
	Mode AlbumSendMode `json:"mode"`
	// Help says what the mode posts, in a line.
	Help string `json:"help"`
	// NeedsVideo is set when the mode posts only videos: an album without one
	// has nothing to post, so a scheduled draw skips it and a catalog, which
	// posts every album in scope, cannot use the mode.
	NeedsVideo bool `json:"needs_video"`
	// Color is the embed accent color for the mode's posts, so a busy channel
	// shows at a glance what kind of post each one is.
	Color int `json:"color"`
	// Display is how a viewer presents an album in this mode when the album
	// leaves its display on auto.
	Display AlbumDisplay `json:"display"`
}

// sendModes lists every mode in the order the dashboard and Discord offer them.
func sendModes() []SendModeSpec {
	return []SendModeSpec{
		{Mode: AlbumSendModeRandom, Help: "A random handful of the album per send", Color: 0x5390ff, Display: AlbumDisplayGrid},
		{Mode: AlbumSendModeSingle, Help: "One file per send", Color: 0x2ecc71, Display: AlbumDisplayGrid},
		{Mode: AlbumSendModeOrder, Help: "The album in order, a batch per send", Color: 0x9b59b6, Display: AlbumDisplayReader},
		{Mode: AlbumSendModeVideo, Help: "Only the album's videos", NeedsVideo: true, Color: 0xe67e22, Display: AlbumDisplayGrid},
		{Mode: AlbumSendModeCustom, Help: "The album's own send settings", Color: 0x1abc9c, Display: AlbumDisplayGrid},
	}
}

// SendModes returns every send mode, in the order they are offered.
func SendModes() []SendModeSpec { return sendModes() }

// LookupSendMode returns the spec for mode.
func LookupSendMode(mode AlbumSendMode) (SendModeSpec, bool) {
	modes := sendModes()

	i := slices.IndexFunc(modes, func(s SendModeSpec) bool { return s.Mode == mode })
	if i < 0 {
		return SendModeSpec{}, false
	}

	return modes[i], true
}

// sendModeNames lists the modes' names, for error messages.
func sendModeNames() []string {
	modes := sendModes()

	out := make([]string, len(modes))
	for i, m := range modes {
		out[i] = string(m.Mode)
	}

	return out
}
