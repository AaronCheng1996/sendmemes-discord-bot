package discord

import (
	"testing"

	"github.com/AaronCheng1996/sendmemes-discord-bot/config"
)

func TestSyncSourceConfigured(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		source   string
		token    string
		username string
		want     bool
	}{
		{name: "pcloud with a token", source: "pcloud", token: "t", want: true},
		{name: "pcloud with a username", source: "pcloud", username: "u", want: true},
		{name: "pcloud without credentials", source: "pcloud", want: false},
		{name: "unset source means pcloud", source: "", want: false},
		{name: "unset source with a token", source: "", token: "t", want: true},
		// The local source has no account at all, so it must sync without one.
		{name: "local without credentials", source: "local", want: true},
		{name: "local, spelled loosely", source: " Local ", want: true},
		{name: "unknown source", source: "s3", token: "t", want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			cfg := &config.Config{}
			cfg.Media.Source = tt.source
			cfg.PCloud.AccessToken = tt.token
			cfg.PCloud.Username = tt.username

			if got := syncSourceConfigured(cfg); got != tt.want {
				t.Errorf("syncSourceConfigured(source=%q token=%q username=%q) = %v, want %v",
					tt.source, tt.token, tt.username, got, tt.want)
			}
		})
	}
}
