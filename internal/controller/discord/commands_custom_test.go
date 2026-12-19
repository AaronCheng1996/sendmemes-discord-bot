package discord

import (
	"context"
	"errors"
	"testing"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/usecase"
	"github.com/bwmarrin/discordgo"
)

// fakeCommands is the custom commands use case, as far as the bot uses it.
type fakeCommands struct {
	usecase.CustomCommands

	byName map[string]entity.CustomCommand
	reply  entity.CommandReply
	err    error
	calls  []entity.CommandCall
}

func (f *fakeCommands) Find(_ context.Context, name string) (entity.CustomCommand, bool, error) {
	c, ok := f.byName[name]
	return c, ok, nil
}

func (f *fakeCommands) Invoke(_ context.Context, _ *entity.CustomCommand, call *entity.CommandCall) (entity.CommandReply, error) {
	f.calls = append(f.calls, *call)
	return f.reply, f.err
}

// textReplier records what a command answered.
type textReplier struct{ texts []string }

func (r *textReplier) Text(content string)           { r.texts = append(r.texts, content) }
func (r *textReplier) Files(string, []fileEntry)     {}
func (r *textReplier) Embed(*discordgo.MessageEmbed) {}

func (r *textReplier) Anchor(string) (channelID, messageID string, err error) { return "", "", nil }

func TestCustomCommandDefinitions(t *testing.T) {
	t.Parallel()

	list := append(commands(),
		customCommand(&entity.CustomCommand{Name: "weather", Description: "Ask the sky", Input: "Which city", InputRequired: true}),
		customCommand(&entity.CustomCommand{Name: "roll", Description: "Roll a die", Manage: true}),
	)

	defs := slashCommands(list)
	seen := map[string]*discordgo.ApplicationCommand{}

	for _, def := range defs {
		if seen[def.Name] != nil {
			t.Errorf("command %q is defined twice", def.Name)
		}

		seen[def.Name] = def
		checkSlashOptions(t, def.Name, def.Description, def.Options)
	}

	weather := seen["weather"]
	if weather == nil || len(weather.Options) != 1 {
		t.Fatalf("weather = %+v, want one option", weather)
	}

	if o := weather.Options[0]; o.Name != customInputOption || !o.Required || o.Type != discordgo.ApplicationCommandOptionString {
		t.Errorf("weather's option = %+v, want a required string called %q", o, customInputOption)
	}

	if roll := seen["roll"]; roll == nil || len(roll.Options) != 0 {
		t.Errorf("roll = %+v, want no options", roll)
	}
}

func TestLookupCommandPrefersTheBotsOwn(t *testing.T) {
	t.Parallel()

	fake := &fakeCommands{byName: map[string]entity.CustomCommand{
		"album":   {Name: "album", Description: "shadow"},
		"weather": {Name: "weather", Description: "Ask the sky", Manage: true},
	}}
	b := &Bot{l: noopLogger{}, commandsUC: fake}

	if cmd, ok := b.lookupCommand(context.Background(), "album"); !ok || cmd.Description == "shadow" {
		t.Errorf("album = %+v, want the bot's own", cmd)
	}

	cmd, ok := b.lookupCommand(context.Background(), "weather")
	if !ok || !cmd.Manage {
		t.Errorf("weather = %+v, %v; want the custom one, Manage set", cmd, ok)
	}

	if _, ok = b.lookupCommand(context.Background(), "nope"); ok {
		t.Error("an unknown name was found")
	}

	if _, ok = (&Bot{l: noopLogger{}}).lookupCommand(context.Background(), "weather"); ok {
		t.Error("a bot without custom commands found one")
	}
}

func TestRunCustom(t *testing.T) {
	t.Parallel()

	cc := &entity.CustomCommand{ID: 3, Name: "weather", Description: "Ask the sky", Input: "Which city"}

	cases := []struct {
		name  string
		reply entity.CommandReply
		err   error
		want  string
	}{
		{name: "answer", reply: entity.CommandReply{Status: 200, Content: "Sunny"}, want: "Sunny"},
		{name: "nothing to say", reply: entity.CommandReply{Status: 204}, want: "Done."},
		{name: "failure", err: errors.New("dial tcp: refused"), want: "`weather` could not get an answer right now."},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			fake := &fakeCommands{reply: tc.reply, err: tc.err}
			b := &Bot{l: noopLogger{}, commandsUC: fake}
			r := &textReplier{}

			customCommand(cc).Run(b, &invocation{
				ctx: context.Background(), channelID: "c1", guildID: "g1", user: "aaron", userID: "u1",
				via: entity.CommandViaSlash, args: map[string]string{customInputOption: " Taipei "}, reply: r,
			})

			if len(r.texts) != 1 || r.texts[0] != tc.want {
				t.Errorf("replied %q, want %q", r.texts, tc.want)
			}

			want := entity.CommandCall{
				Input: "Taipei", User: entity.CommandUser{ID: "u1", Name: "aaron"},
				GuildID: "g1", ChannelID: "c1", Via: entity.CommandViaSlash,
			}
			if len(fake.calls) != 1 || fake.calls[0] != want {
				t.Errorf("called with %+v, want %+v", fake.calls, want)
			}
		})
	}
}

func TestCommandNamesCoverTheTable(t *testing.T) {
	t.Parallel()

	names := map[string]bool{}
	for _, n := range CommandNames() {
		names[n] = true
	}

	for _, n := range []string{"ping", "album", "full_album", "schedule"} {
		if !names[n] {
			t.Errorf("CommandNames() lacks %q", n)
		}
	}
}
