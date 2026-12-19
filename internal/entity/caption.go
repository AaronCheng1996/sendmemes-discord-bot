package entity

import "slices"

// Caption placeholder contexts: the kinds of post a caption template renders
// for, each with its own set of placeholders. A trigger names its context in
// TriggerSpec.Tokens.
const (
	// CaptionContextScheduled is a post about one album in its send mode: a
	// scheduled draw, a catalog post, a test send.
	CaptionContextScheduled = "scheduled"
	// CaptionContextDiscovery is a post about what a sync just found.
	CaptionContextDiscovery = "discovery"
	// CaptionContextDigest is a recap of a period.
	CaptionContextDigest = "digest"
)

// Caption placeholder groups. A context is a list of groups.
const (
	captionGroupCommon    = "common"
	captionGroupAlbum     = "album"
	captionGroupScheduled = "scheduled"
	captionGroupDiscovery = "discovery"
	captionGroupDigest    = "digest"
)

// CaptionToken is one caption placeholder. A placeholder the context does not
// have is left verbatim in the post, so a wrong one is visible.
type CaptionToken struct {
	Token string `json:"token"`
	// Group is the set of contexts it belongs to (see CaptionContextSpec).
	Group string `json:"group"`
	Help  string `json:"help"`
	// Sample is a plausible value for a message preview. The dashboard
	// replaces the time-dependent ones with the current time.
	Sample string `json:"sample"`
}

// CaptionContextSpec is one caption context and the groups of placeholders it
// renders.
type CaptionContextSpec struct {
	Name   string   `json:"name"`
	Label  string   `json:"label"`
	Groups []string `json:"groups"`
}

// captionTokens lists every placeholder, grouped, in the order the dashboard
// lists them. internal/controller/discord's token tests fail if a renderer
// and this table disagree.
func captionTokens() []CaptionToken {
	return []CaptionToken{
		{"{rule}", captionGroupCommon, "the rule name", "this rule"},
		{"{channel}", captionGroupCommon, "a link to the channel", "#memes"},
		{"{date}", captionGroupCommon, "today, 2026-12-12", "2026-12-12"},
		{"{time}", captionGroupCommon, "the time, 20:00", "20:00"},
		{"{datetime}", captionGroupCommon, "date and time", "2026-12-12 20:00"},
		{"{weekday}", captionGroupCommon, "the day, Saturday", "Saturday"},

		{"{album}", captionGroupAlbum, "the album name", "貓貓"},
		{"{album_id}", captionGroupAlbum, "the album's id", "12"},
		{"{shown}", captionGroupAlbum, "files in this message", "4"},
		{"{album_images}", captionGroupAlbum, "images the album holds", "86"},
		{"{album_videos}", captionGroupAlbum, "videos the album holds", "3"},
		{"{album_total}", captionGroupAlbum, "files the album holds", "89"},
		{
			AttributeTokenFamily, captionGroupAlbum,
			"an album attribute: text, a number, true/false, or a list joined with commas; " +
				"nested keys join with dots, {attr.series.name}",
			"Ghibli",
		},

		{"{mode}", captionGroupScheduled, "the send mode", "Random"},
		{"{rating}", captionGroupScheduled, "the album's rating", "8"},
		{"{last_sent}", captionGroupScheduled, "when the album was last sent", "2026-12-12 09:00"},

		{"{new_images}", captionGroupDiscovery, "images this sync found", "12"},
		{"{new_videos}", captionGroupDiscovery, "videos this sync found", "1"},
		{"{new_total}", captionGroupDiscovery, "files this sync found", "13"},

		{"{period}", captionGroupDigest, "the period covered, 12/05 – 12/12", "12/05 – 12/12"},
		{"{period_start}", captionGroupDigest, "start of the period", "2026-12-05 20:00"},
		{"{period_end}", captionGroupDigest, "end of the period", "2026-12-12 20:00"},
		{"{new_album_count}", captionGroupDigest, "albums created in the period", "3"},
		{"{new_image_count}", captionGroupDigest, "images added in the period", "128"},
		{"{new_video_count}", captionGroupDigest, "videos added in the period", "6"},
		{"{new_file_count}", captionGroupDigest, "files added in the period", "134"},
		{
			"{new_albums}", captionGroupDigest, `list of new albums (10 at most, then "…and N more")`,
			"• 城堡 — 42 images\n• 紅石 — 12 images, 3 videos\n• 抽卡 — 7 images",
		},
		{"{updated_album_count}", captionGroupDigest, "existing albums that gained files", "5"},
		{
			"{updated_albums}", captionGroupDigest, "list of albums that gained files",
			"• Vtuber — +31 images\n• 迷因精選 — +18 images\n…and 3 more",
		},
		{"{sent_album_count}", captionGroupDigest, "albums posted in the period", "14"},
		{
			"{top_albums}", captionGroupDigest, `the five best-rated albums, "1. name (rating)"`,
			"1. 迷因精選 (12)\n2. Vtuber (9)\n3. 貓貓 (8)\n4. 貓咪梗 (7)\n5. 城堡 (6)",
		},
		{"{library_albums}", captionGroupDigest, "albums in the library", "23"},
		{"{library_images}", captionGroupDigest, "images in the library", "5611"},
		{"{library_videos}", captionGroupDigest, "videos in the library", "209"},
		{"{library_total}", captionGroupDigest, "files in the library", "5820"},
	}
}

// captionContexts lists every context and the groups it renders.
func captionContexts() []CaptionContextSpec {
	return []CaptionContextSpec{
		{
			Name: CaptionContextScheduled, Label: "Album posts",
			Groups: []string{captionGroupAlbum, captionGroupScheduled, captionGroupCommon},
		},
		{
			Name: CaptionContextDiscovery, Label: "New album / files",
			Groups: []string{captionGroupAlbum, captionGroupDiscovery, captionGroupCommon},
		},
		{
			Name: CaptionContextDigest, Label: "Digests",
			Groups: []string{captionGroupDigest, captionGroupCommon},
		},
	}
}

// CaptionTokens returns every placeholder.
func CaptionTokens() []CaptionToken { return captionTokens() }

// CaptionContexts returns every context.
func CaptionContexts() []CaptionContextSpec { return captionContexts() }

// AttributeTokenFamily stands for every {attr.<key>} placeholder: one per
// attribute an album has, so the table lists the family rather than names it
// cannot know. CaptionTokensFor leaves it out, since nothing renders it by
// that name.
const AttributeTokenFamily = "{attr.KEY}" //nolint:gosec // G101: a caption placeholder, not a credential

// CaptionTokensFor lists the placeholders context renders, in table order, or
// nil for an unknown context.
func CaptionTokensFor(context string) []string {
	ctxs := captionContexts()

	i := slices.IndexFunc(ctxs, func(c CaptionContextSpec) bool { return c.Name == context })
	if i < 0 {
		return nil
	}

	var out []string

	for _, t := range captionTokens() {
		if t.Token != AttributeTokenFamily && slices.Contains(ctxs[i].Groups, t.Group) {
			out = append(out, t.Token)
		}
	}

	return out
}
