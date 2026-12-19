package mediasource

import (
	"testing"

	"github.com/AaronCheng1996/sendmemes-discord-bot/config"
	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
)

// Every kind stamps its name on the images it syncs, and only names in
// entity.ManagedMediaSources are resolved through a source afterwards. A kind
// missing from that list would sync images nothing could ever open.
func TestKindsAreManaged(t *testing.T) {
	t.Parallel()

	for _, name := range Names() {
		if !entity.IsManagedMediaSource(name) {
			t.Errorf("source %q is not in entity.ManagedMediaSources", name)
		}
	}
}

func TestSelectedReady(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		source   string
		token    string
		username string
		index    string
		want     bool
		wantErr  bool
	}{
		{name: "pcloud with a token", source: "pcloud", token: "t", want: true},
		{name: "pcloud with a username", source: "pcloud", username: "u", want: true},
		{name: "pcloud without credentials", source: "pcloud", want: false},
		{name: "unset source means pcloud", source: "", want: false},
		{name: "unset source with a token", source: "", token: "t", want: true},
		// The local source has no account at all, so it must sync without one.
		{name: "local without credentials", source: "local", want: true},
		{name: "local, spelled loosely", source: " Local ", want: true},
		{name: "unknown source", source: "s3", token: "t", wantErr: true},
		{name: "http without an index", source: "http", want: false},
		{name: "http with an index", source: "http", index: "https://example.com/index.json", want: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			cfg := &config.Config{}
			cfg.Media.Source = tt.source
			cfg.PCloud.AccessToken = tt.token
			cfg.PCloud.Username = tt.username
			cfg.Media.HTTPIndexURL = tt.index

			k, err := Selected(cfg)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("Selected(%q) = %q, want an error", tt.source, k.Name)
				}

				return
			}
			if err != nil {
				t.Fatalf("Selected(%q): %v", tt.source, err)
			}
			if got := k.Ready(cfg); got != tt.want {
				t.Errorf("Ready(source=%q token=%q username=%q) = %v, want %v",
					tt.source, tt.token, tt.username, got, tt.want)
			}
		})
	}
}
