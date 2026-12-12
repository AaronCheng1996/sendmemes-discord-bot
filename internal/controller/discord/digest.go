package discord

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
	"github.com/bwmarrin/discordgo"
)

// Discord's own size limits, which a digest can approach: its lists are capped,
// but album names are not.
const (
	maxContentLen     = 2000
	maxEmbedTitle     = 256
	maxEmbedDesc      = 4096
	maxEmbedFooterLen = 2048
)

// embedColorDigest sets a digest apart from album posts, whose colors follow
// the album's send mode.
const embedColorDigest = 0xf1c40f

// digestShortPeriod is the span below which a period is shown with times, not
// just dates: "12/12 06:00 – 18:00" says more than "12/12 – 12/12". It sits
// well under a day so a daily digest that fired a moment early still reads as
// dates.
const digestShortPeriod = 20 * time.Hour

// digestEmptyList is what a list placeholder renders when its list is empty. A
// known placeholder is always expanded — only unknown ones stay verbatim — so
// an empty list needs a visible word rather than a blank line.
const digestEmptyList = "none"

// errDigestNotDelivered reports a digest Discord did not accept. The reason is
// already logged, and noted in the channel, by sendWithBackoff.
var errDigestNotDelivered = errors.New("the digest could not be posted (see the server logs)")

// formatPeriod renders a digest period in loc, e.g. "12/05 – 12/12", with
// clock times when it spans less than a day and years when it crosses one.
func formatPeriod(since, until time.Time, loc *time.Location) string {
	since, until = since.In(loc), until.In(loc)

	if until.Sub(since) < digestShortPeriod {
		if sameDay(since, until) {
			return since.Format("01/02 15:04") + " – " + until.Format("15:04")
		}

		return since.Format("01/02 15:04") + " – " + until.Format("01/02 15:04")
	}

	if since.Year() != until.Year() {
		return since.Format("2006/01/02") + " – " + until.Format("2006/01/02")
	}

	return since.Format("01/02") + " – " + until.Format("01/02")
}

func sameDay(a, b time.Time) bool {
	ay, am, ad := a.Date()
	by, bm, bd := b.Date()

	return ay == by && am == bm && ad == bd
}

// mediaPhrase words an image/video pair, leaving out a zero half: "3 images,
// 1 video", "2 videos". sign prefixes each count ("+" for arrivals). Both zero
// yields "".
func mediaPhrase(images, videos int, sign string) string {
	var parts []string
	if images > 0 {
		parts = append(parts, sign+countPhrase(images, "image"))
	}

	if videos > 0 {
		parts = append(parts, sign+countPhrase(videos, "video"))
	}

	return strings.Join(parts, ", ")
}

// albumLines renders one digest list as newline-separated lines, adding an
// "…and N more" line when total says the list was cut short.
func albumLines(albums []entity.DigestAlbum, total int, line func(int, entity.DigestAlbum) string) string {
	if len(albums) == 0 {
		return digestEmptyList
	}

	lines := make([]string, 0, len(albums)+1)
	for i, a := range albums {
		lines = append(lines, line(i, a))
	}

	if more := total - len(albums); more > 0 {
		lines = append(lines, fmt.Sprintf("…and %d more", more))
	}

	return strings.Join(lines, "\n")
}

// newAlbumLine renders "• Cats — 3 images, 1 video".
func newAlbumLine(_ int, a entity.DigestAlbum) string {
	if what := mediaPhrase(a.Images, a.Videos, ""); what != "" {
		return "• " + a.Name + " — " + what
	}

	return "• " + a.Name
}

// updatedAlbumLine renders "• Memes — +12 images".
func updatedAlbumLine(_ int, a entity.DigestAlbum) string {
	return "• " + a.Name + " — " + mediaPhrase(a.Images, a.Videos, "+")
}

// topAlbumLine renders "1. Cats (12)", the number being the album's rating.
func topAlbumLine(i int, a entity.DigestAlbum) string {
	return fmt.Sprintf("%d. %s (%d)", i+1, a.Name, a.Rating)
}

// digestTokens is the placeholder set of a digest. It shares the time and
// context placeholders with every other post; the rest describe the period
// and the rule's scope.
func digestTokens(s *entity.DigestSummary, sc sendContext, loc *time.Location) map[string]string {
	tokens := timeTokens()
	addContextTokens(tokens, sc)

	itoa := strconv.Itoa
	tokens["{period}"] = formatPeriod(s.Since, s.Until, loc)
	tokens["{period_start}"] = s.Since.In(loc).Format("2006-01-02 15:04")
	tokens["{period_end}"] = s.Until.In(loc).Format("2006-01-02 15:04")
	tokens["{new_album_count}"] = itoa(s.NewAlbumCount)
	tokens["{new_image_count}"] = itoa(s.NewImages)
	tokens["{new_video_count}"] = itoa(s.NewVideos)
	tokens["{new_file_count}"] = itoa(s.NewTotal())
	tokens["{new_albums}"] = albumLines(s.NewAlbums, s.NewAlbumCount, newAlbumLine)
	tokens["{updated_album_count}"] = itoa(s.UpdatedAlbumCount)
	tokens["{updated_albums}"] = albumLines(s.UpdatedAlbums, s.UpdatedAlbumCount, updatedAlbumLine)
	tokens["{sent_album_count}"] = itoa(s.SentAlbums)
	tokens["{top_albums}"] = albumLines(s.TopAlbums, len(s.TopAlbums), topAlbumLine)
	tokens["{library_albums}"] = itoa(s.LibraryAlbums)
	tokens["{library_images}"] = itoa(s.LibraryImages)
	tokens["{library_videos}"] = itoa(s.LibraryVideos)
	tokens["{library_total}"] = itoa(s.LibraryTotal())

	return tokens
}

// defaultDigestTitle is the headline when no style layer sets one.
const defaultDigestTitle = "📰 Digest · {period}"

// defaultDigestBody is the built-in digest text: a one-line headline of what
// arrived, then whichever lists have something in them, then the library.
// A quiet period still posts — it says so, and still shows the top albums —
// because a digest that silently skips a week is indistinguishable from a bot
// that stopped working.
func defaultDigestBody(s *entity.DigestSummary) string {
	var sb strings.Builder

	if s.Quiet() {
		sb.WriteString("Nothing new this time.")
	} else {
		var parts []string
		if what := mediaPhrase(s.NewImages, s.NewVideos, "+"); what != "" {
			parts = append(parts, what)
		}

		if s.NewAlbumCount > 0 {
			parts = append(parts, countPhrase(s.NewAlbumCount, "new album"))
		}

		sb.WriteString("**" + strings.Join(parts, " · ") + "**")
	}

	writeSection := func(heading string, show bool, lines string) {
		if show {
			sb.WriteString("\n\n**" + heading + "**\n" + lines)
		}
	}
	writeSection("New albums", s.NewAlbumCount > 0, albumLines(s.NewAlbums, s.NewAlbumCount, newAlbumLine))
	writeSection("More in", s.UpdatedAlbumCount > 0, albumLines(s.UpdatedAlbums, s.UpdatedAlbumCount, updatedAlbumLine))
	writeSection("Top rated", len(s.TopAlbums) > 0, albumLines(s.TopAlbums, len(s.TopAlbums), topAlbumLine))

	fmt.Fprintf(&sb, "\n\n📚 %s in the library", countPhrase(s.LibraryAlbums, "album"))

	if what := mediaPhrase(s.LibraryImages, s.LibraryVideos, ""); what != "" {
		sb.WriteString(" · " + what)
	}

	if s.SentAlbums > 0 {
		fmt.Fprintf(&sb, "\n📤 %s posted in this period", countPhrase(s.SentAlbums, "album"))
	}

	return sb.String()
}

// digestMessage resolves a digest against its merged style. Unlike an album
// post, a digest always has a headline: with no title configured it gets the
// built-in one, so a plain-text digest still opens with what it covers.
func digestMessage(style *entity.MessageStyle, s *entity.DigestSummary, sc sendContext, loc *time.Location) renderedMessage {
	tokens := digestTokens(s, sc, loc)

	m := renderMessage(*style, tokens, defaultDigestBody(s), sc.Test)
	if m.Title == "" {
		m.Title = renderCaption(defaultDigestTitle, tokens, "")
	}

	return m
}

// digestPayload shapes a rendered digest as a message: an embed, or plain text
// with the headline in bold. footer is the embed footer used when the style
// sets none.
func digestPayload(m *renderedMessage, footer string) *discordgo.MessageSend {
	if !m.UseEmbed {
		return &discordgo.MessageSend{Content: clampRunes(plainContent(*m), maxContentLen)}
	}

	if m.Footer != "" {
		footer = m.Footer
	}

	embed := &discordgo.MessageEmbed{
		Title:       clampRunes(m.headline(""), maxEmbedTitle),
		Description: clampRunes(m.Body, maxEmbedDesc),
		Color:       digestColor(m.Style.Color),
		Footer:      &discordgo.MessageEmbedFooter{Text: clampRunes(footer, maxEmbedFooterLen)},
		URL:         m.Style.URL,
	}
	if m.Author != "" {
		embed.Author = &discordgo.MessageEmbedAuthor{Name: m.Author}
	}

	if m.Style.TimestampEnabled() {
		embed.Timestamp = time.Now().Format(time.RFC3339)
	}

	return &discordgo.MessageSend{Embeds: []*discordgo.MessageEmbed{embed}}
}

// digestColor honors a configured "#rrggbb", falling back to the digest's own
// color rather than to a send mode's.
func digestColor(hex string) int {
	if v, ok := parseHexColor(hex); ok {
		return v
	}

	return embedColorDigest
}

// digestFooter is the embed footer a digest gets when its style sets none.
func digestFooter(rule *entity.DeliveryRule) string {
	if rule.Name != "" {
		return "Digest · " + rule.Name
	}

	return fmt.Sprintf("Digest · rule #%d", rule.ID)
}

// clampRunes cuts s to at most n runes, marking the cut with an ellipsis.
// Discord rejects a whole message over one oversized field, so a long album
// name must cost the tail of the text, not the post.
func clampRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}

	return string(r[:n-1]) + "…"
}

// digestTaskName labels a digest rule's runs in the System log.
func digestTaskName(rule *entity.DeliveryRule) string {
	if rule.Name != "" {
		return rule.Name
	}

	return fmt.Sprintf("rule #%d", rule.ID)
}

// sendDigest summarizes rule's period and posts it to the rule's channel.
// firedAt is the schedule tick being served, or now for a preview (test).
func (b *Bot) sendDigest(ctx context.Context, rule *entity.DeliveryRule, firedAt time.Time, test bool) (*discordgo.Message, entity.DigestSummary, error) {
	summary, err := b.digestUC.Summarize(ctx, rule, firedAt)
	if err != nil {
		return nil, entity.DigestSummary{}, err
	}

	style := entity.MergeMessageStyle(b.appStyle(ctx), rule.Style())
	sc := sendContext{Test: test, RuleName: rule.Name, ChannelID: rule.ChannelID}
	m := digestMessage(&style, &summary, sc, time.Local)
	payload := digestPayload(&m, digestFooter(rule))

	// Not through channelSendEmbed: a digest gets no auto-reaction, since a
	// thumbs-up on it would rate nothing.
	msg := b.sendWithBackoff(rule.ChannelID, "This digest", nil, payload)
	if msg == nil {
		return nil, summary, errDigestNotDelivered
	}

	return msg, summary, nil
}

// doDigestSend posts one scheduled digest and records the run. Only a digest
// that actually went out moves the rule's period forward; a failed one leaves
// it, so the next digest still covers what this one could not post.
func (b *Bot) doDigestSend(rule *entity.DeliveryRule, firedAt time.Time) {
	ctx := context.Background()
	started := time.Now().UTC()

	msg, summary, err := b.sendDigest(ctx, rule, firedAt, false)

	detail := map[string]any{
		"rule_id":     rule.ID,
		"channel_id":  rule.ChannelID,
		"album_scope": rule.AlbumFilter.Describe(),
	}
	status, line := entity.TaskRunFailed, "Digest failed"

	if !summary.Until.IsZero() {
		period := formatPeriod(summary.Since, summary.Until, time.Local)
		detail["period_since"] = summary.Since.UTC().Format(time.RFC3339)
		detail["period_until"] = summary.Until.UTC().Format(time.RFC3339)
		detail["new_albums"] = summary.NewAlbumCount
		detail["new_images"] = summary.NewImages
		detail["new_videos"] = summary.NewVideos
		line = fmt.Sprintf("Digest for %s failed", period)

		if err == nil {
			status = entity.TaskRunSucceeded
			line = fmt.Sprintf("Posted the digest for %s: %s, +%d file(s)",
				period, countPhrase(summary.NewAlbumCount, "new album"), summary.NewTotal())
		}
	}

	if msg != nil {
		detail["message_id"] = msg.ID
		b.digestUC.MarkFired(rule.ID, summary.Until)
	}

	if err != nil {
		b.l.Error(fmt.Errorf("digest rule %d: %w", rule.ID, err))
	}

	b.recordRun(ctx, &entity.TaskRun{
		Source:    entity.TaskRunSourceDigest,
		Task:      digestTaskName(rule),
		Status:    status,
		StartedAt: started,
		Summary:   line,
		Detail:    detail,
		Error:     errText(err),
	})
}
