package discord

import (
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
	"github.com/bwmarrin/discordgo"
)

// The dashboard lists the placeholders of entity.CaptionTokensFor, and the bot
// renders the ones its token builders produce. These tests keep the two equal,
// so a placeholder is never offered that renders verbatim, nor rendered
// without being offered.
func TestCaptionTokensMatchTheTable(t *testing.T) {
	t.Parallel()

	sent := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)
	album := entity.Album{ID: 12, Name: "a", SendMode: entity.AlbumSendModeRandom, PositiveRating: 3, LastSentAt: &sent}
	counts := albumCounts{Images: 2, Videos: 1, Known: true}
	sc := sendContext{RuleName: "r", ChannelID: "1"}

	tests := map[string]map[string]string{
		entity.CaptionContextScheduled: albumTokens(album, 2, counts, sc),
		entity.CaptionContextDiscovery: discoveryTokens(album, entity.SyncEvent{NewImages: 1}, 1, counts, sc),
		entity.CaptionContextDigest:    digestTokens(&entity.DigestSummary{Since: sent, Until: sent.Add(time.Hour)}, sc, time.UTC),
	}

	for _, c := range entity.CaptionContexts() {
		rendered, ok := tests[c.Name]
		if !ok {
			t.Errorf("context %q has no renderer under test", c.Name)
			continue
		}

		got := slices.Sorted(maps.Keys(rendered))
		want := slices.Sorted(slices.Values(entity.CaptionTokensFor(c.Name)))

		if !slices.Equal(got, want) {
			t.Errorf("context %q renders %q, the table lists %q", c.Name, got, want)
		}
	}
}

func TestEveryTriggerNamesAKnownCaptionContext(t *testing.T) {
	t.Parallel()

	for _, tr := range entity.Triggers() {
		if len(entity.CaptionTokensFor(tr.Tokens)) == 0 {
			t.Errorf("trigger %q names caption context %q, which has no placeholders", tr.Type, tr.Tokens)
		}
	}
}

func TestEverySendModeHasADeliverer(t *testing.T) {
	t.Parallel()

	d := deliverers()
	for _, m := range entity.SendModes() {
		if _, ok := d[m.Mode]; !ok {
			t.Errorf("send mode %q has no deliverer", m.Mode)
		}
	}
	if len(d) != len(entity.SendModes()) {
		t.Errorf("%d deliverers for %d send modes", len(d), len(entity.SendModes()))
	}
}

func TestCommandTable(t *testing.T) {
	t.Parallel()

	// Discord rejects the whole bulk registration over one bad definition, so
	// check what it checks: unique names, descriptions present, and required
	// options before optional ones.
	seen := map[string]bool{}
	for _, def := range slashCommands(commands()) {
		if seen[def.Name] {
			t.Errorf("command %q is defined twice", def.Name)
		}
		seen[def.Name] = true
		checkSlashOptions(t, def.Name, def.Description, def.Options)
	}
}

func checkSlashOptions(t *testing.T, name, desc string, opts []*discordgo.ApplicationCommandOption) {
	t.Helper()

	if desc == "" || len(desc) > 100 {
		t.Errorf("%s: description %q must be 1-100 characters", name, desc)
	}
	optional := false
	for _, o := range opts {
		if o.Type == discordgo.ApplicationCommandOptionSubCommand {
			checkSlashOptions(t, name+" "+o.Name, o.Description, o.Options)
			continue
		}
		if o.Required && optional {
			t.Errorf("%s: required option %q follows an optional one", name, o.Name)
		}
		optional = optional || !o.Required
		if o.Description == "" {
			t.Errorf("%s: option %q has no description", name, o.Name)
		}
	}
}

func TestParsePrefixArgs(t *testing.T) {
	t.Parallel()

	opts := []commandOption{
		{Name: "mode", Required: true},
		{Name: "name", Required: true, Rest: true},
	}
	args, ok := parsePrefixArgs(opts, "  Order  My Album ")
	if !ok || args["mode"] != "Order" || args["name"] != "My Album" {
		t.Fatalf("parsePrefixArgs = %q, %v", args, ok)
	}
	if _, ok = parsePrefixArgs(opts, "Order"); ok {
		t.Error("a missing required Rest option should fail")
	}
}
