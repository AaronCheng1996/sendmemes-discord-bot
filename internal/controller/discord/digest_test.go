package discord

import (
	"strings"
	"testing"
	"time"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
)

// digestLoc pins the tests to one zone so the rendered dates do not depend on
// the machine running them.
// weeklyFooter is the default footer of a digest rule named Weekly.
const weeklyFooter = "Digest · Weekly"

var digestLoc = time.FixedZone("UTC+8", 8*60*60) //nolint:gochecknoglobals // test fixture

// digestAt is a time in December 2026, the month the fixtures are set in.
func digestAt(day, hour int) time.Time {
	return time.Date(2026, time.December, day, hour, 0, 0, 0, digestLoc)
}

// busySummary is a week with a little of everything, including lists long
// enough to be cut short.
func busySummary() *entity.DigestSummary {
	return &entity.DigestSummary{
		Since: digestAt(5, 9),
		Until: digestAt(12, 9),
		NewAlbums: []entity.DigestAlbum{
			{ID: 1, Name: "Cats", Images: 3, Videos: 1},
			{ID: 2, Name: "Empty", Images: 0},
		},
		NewAlbumCount: 4,
		UpdatedAlbums: []entity.DigestAlbum{
			{ID: 3, Name: "Memes", Images: 12},
		},
		UpdatedAlbumCount: 1,
		NewImages:         15,
		NewVideos:         1,
		SentAlbums:        7,
		TopAlbums: []entity.DigestAlbum{
			{ID: 3, Name: "Memes", Rating: 12},
			{ID: 1, Name: "Cats", Rating: 1},
		},
		LibraryAlbums: 23,
		LibraryImages: 5610,
		LibraryVideos: 393,
	}
}

func TestFormatPeriod(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		since, until time.Time
		want         string
	}{
		{"a week reads as dates", digestAt(5, 9), digestAt(12, 9), "12/05 – 12/12"},
		{"a day reads as dates", digestAt(11, 9), digestAt(12, 9), "12/11 – 12/12"},
		// A daily digest whose previous fire ran a moment late must not flip
		// to the clock-time format.
		{"a day a second short still reads as dates", digestAt(11, 9).Add(time.Second), digestAt(12, 9), "12/11 – 12/12"},
		{"hours within one day", digestAt(12, 6), digestAt(12, 18), "12/12 06:00 – 18:00"},
		{"hours across midnight", digestAt(11, 18), digestAt(12, 6), "12/11 18:00 – 12/12 06:00"},
		{"across new year", digestAt(29, 9), time.Date(2027, 1, 5, 9, 0, 0, 0, digestLoc), "2026/12/29 – 2027/01/05"},
		// The zone is applied before formatting: 20:00 UTC on 12/11 is 12/12 in UTC+8.
		{"rendered in the given zone", time.Date(2026, 12, 4, 20, 0, 0, 0, time.UTC), time.Date(2026, 12, 11, 20, 0, 0, 0, time.UTC), "12/05 – 12/12"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := formatPeriod(tt.since, tt.until, digestLoc); got != tt.want {
				t.Fatalf("formatPeriod = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestDigestTokens(t *testing.T) {
	t.Parallel()

	tokens := digestTokens(busySummary(), sendContext{RuleName: "Weekly", ChannelID: "42"}, digestLoc)

	tests := []struct {
		tmpl string
		want string
	}{
		{"{period}", "12/05 – 12/12"},
		{"{period_start} → {period_end}", "2026-12-05 09:00 → 2026-12-12 09:00"},
		{"{new_album_count}/{new_image_count}/{new_video_count}/{new_file_count}", "4/15/1/16"},
		{"{updated_album_count}", "1"},
		{"{sent_album_count}", "7"},
		{"{library_albums}: {library_images}+{library_videos}={library_total}", "23: 5610+393=6003"},
		{"{rule} in {channel}", "Weekly in <#42>"},
		// The list is capped at what the repo returned; the rest is counted.
		{"{new_albums}", "• Cats — 3 images, 1 video\n• Empty\n…and 2 more"},
		{"{updated_albums}", "• Memes — +12 images"},
		{"{top_albums}", "1. Memes (12)\n2. Cats (1)"},
		// The existing convention: what this context does not know stays put.
		{"{album} {new_images}", "{album} {new_images}"},
	}

	for _, tt := range tests {
		if got := renderCaption(tt.tmpl, tokens, ""); got != tt.want {
			t.Errorf("renderCaption(%q) = %q, want %q", tt.tmpl, got, tt.want)
		}
	}
}

func TestDigestTokensEmptyLists(t *testing.T) {
	t.Parallel()

	tokens := digestTokens(&entity.DigestSummary{Since: digestAt(5, 9), Until: digestAt(12, 9)}, sendContext{}, digestLoc)

	const tmpl = "{new_albums}|{updated_albums}|{top_albums}|{new_file_count}"
	if got, want := renderCaption(tmpl, tokens, ""), "none|none|none|0"; got != want {
		t.Fatalf("renderCaption(%q) = %q, want %q", tmpl, got, want)
	}
}

func TestDefaultDigestBody(t *testing.T) {
	t.Parallel()

	body := defaultDigestBody(busySummary())

	for _, want := range []string{
		"**+15 images, +1 video · 4 new albums**",
		"**New albums**\n• Cats — 3 images, 1 video\n• Empty\n…and 2 more",
		"**More in**\n• Memes — +12 images",
		"**Top rated**\n1. Memes (12)\n2. Cats (1)",
		"📚 23 albums in the library · 5610 images, 393 videos",
		"📤 7 albums posted in this period",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("default body is missing %q:\n%s", want, body)
		}
	}
}

func TestDefaultDigestBodyQuietPeriod(t *testing.T) {
	t.Parallel()

	quiet := entity.DigestSummary{
		TopAlbums:     []entity.DigestAlbum{{Name: "Memes", Rating: 3}},
		LibraryAlbums: 1,
		LibraryImages: 10,
	}
	body := defaultDigestBody(&quiet)

	if !strings.HasPrefix(body, "Nothing new this time.") {
		t.Fatalf("a quiet period should say so up front:\n%s", body)
	}

	// Sections with nothing in them are left out, but the top albums are not
	// about the period and still show.
	for _, absent := range []string{"New albums", "More in", "posted in this period"} {
		if strings.Contains(body, absent) {
			t.Errorf("quiet body should not mention %q:\n%s", absent, body)
		}
	}

	if !strings.Contains(body, "1. Memes (3)") {
		t.Errorf("quiet body should still list the top albums:\n%s", body)
	}
}

func TestDigestMessageDefaults(t *testing.T) {
	t.Parallel()

	m := digestMessage(&entity.MessageStyle{}, busySummary(), sendContext{}, digestLoc)

	if !m.UseEmbed {
		t.Fatal("a digest with no style should follow the built-in embed default")
	}

	if m.Title != "📰 Digest · 12/05 – 12/12" {
		t.Fatalf("Title = %q, want the built-in headline", m.Title)
	}

	if m.Body != defaultDigestBody(busySummary()) {
		t.Fatalf("Body should fall back to the built-in digest text, got %q", m.Body)
	}
}

func TestDigestMessageStyleLayers(t *testing.T) {
	t.Parallel()

	plain := false
	style := entity.MergeMessageStyle(
		entity.MessageStyle{UseEmbed: &plain, Body: "app body"}, // app defaults
		entity.MessageStyle{Title: "Week of {period}", Body: "{new_album_count} new: {new_albums}"},
	)
	m := digestMessage(&style, busySummary(), sendContext{Test: true}, digestLoc)

	if m.UseEmbed {
		t.Fatal("the app layer turned embeds off")
	}

	want := "**[TEST] Week of 12/05 – 12/12**\n4 new: • Cats — 3 images, 1 video\n• Empty\n…and 2 more"
	if got := plainContent(m); got != want {
		t.Fatalf("plainContent = %q, want %q", got, want)
	}
}

func TestDigestPayloadEmbed(t *testing.T) {
	t.Parallel()

	m := digestMessage(&entity.MessageStyle{}, busySummary(), sendContext{Test: true}, digestLoc)
	payload := digestPayload(&m, weeklyFooter)

	if payload.Content != "" || len(payload.Embeds) != 1 {
		t.Fatalf("want exactly one embed and no content, got %+v", payload)
	}

	embed := payload.Embeds[0]
	if embed.Title != "[TEST] 📰 Digest · 12/05 – 12/12" {
		t.Errorf("Title = %q, want the test marker in front of the headline", embed.Title)
	}

	if embed.Color != embedColorDigest {
		t.Errorf("Color = %#x, want the digest color", embed.Color)
	}

	if embed.Footer == nil || embed.Footer.Text != weeklyFooter {
		t.Errorf("Footer = %+v, want the rule's default footer", embed.Footer)
	}

	if embed.Image != nil || embed.Thumbnail != nil {
		t.Error("a digest carries no image")
	}
}

func TestDigestPayloadHonorsStyle(t *testing.T) {
	t.Parallel()

	style := entity.MessageStyle{Color: "#112233", Footer: "Sent for {rule}", URL: "https://example.com"}
	m := digestMessage(&style, busySummary(), sendContext{RuleName: "Weekly"}, digestLoc)
	embed := digestPayload(&m, "unused").Embeds[0]

	if embed.Color != 0x112233 {
		t.Errorf("Color = %#x, want the configured one", embed.Color)
	}

	if embed.Footer.Text != "Sent for Weekly" {
		t.Errorf("Footer = %q, want the configured one rendered", embed.Footer.Text)
	}

	if embed.URL != "https://example.com" {
		t.Errorf("URL = %q, want the configured link", embed.URL)
	}
}

func TestDigestPayloadClampsLongText(t *testing.T) {
	t.Parallel()

	long := strings.Repeat("x", 5000)
	plain := false

	text := digestPayload(&renderedMessage{UseEmbed: false, Body: long, Style: entity.MessageStyle{UseEmbed: &plain}}, "")
	if n := len([]rune(text.Content)); n != maxContentLen {
		t.Errorf("plain content is %d runes, want it clamped to %d", n, maxContentLen)
	}

	embed := digestPayload(&renderedMessage{UseEmbed: true, Title: long, Body: long}, long).Embeds[0]
	if len([]rune(embed.Title)) != maxEmbedTitle || len([]rune(embed.Description)) != maxEmbedDesc ||
		len([]rune(embed.Footer.Text)) != maxEmbedFooterLen {
		t.Errorf("embed fields not clamped: title %d, description %d, footer %d",
			len([]rune(embed.Title)), len([]rune(embed.Description)), len([]rune(embed.Footer.Text)))
	}
}

func TestClampRunes(t *testing.T) {
	t.Parallel()

	if got := clampRunes("短い", 5); got != "短い" {
		t.Errorf("clampRunes kept-short = %q", got)
	}

	// Multi-byte runes are counted as runes, so a cut never splits one.
	if got := clampRunes("日本語のテキスト", 4); got != "日本語…" {
		t.Errorf("clampRunes = %q, want %q", got, "日本語…")
	}
}

func TestDigestFooterAndTaskName(t *testing.T) {
	t.Parallel()

	named := entity.DeliveryRule{ID: 4, Name: "Weekly"}
	unnamed := entity.DeliveryRule{ID: 4}

	if got := digestFooter(&named); got != weeklyFooter {
		t.Errorf("digestFooter(named) = %q", got)
	}

	if got := digestFooter(&unnamed); got != "Digest · rule #4" {
		t.Errorf("digestFooter(&unnamed) = %q", got)
	}

	if got := digestTaskName(&unnamed); got != "rule #4" {
		t.Errorf("digestTaskName(&unnamed) = %q", got)
	}
}
