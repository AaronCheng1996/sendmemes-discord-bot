// Package mediasource is the registry of media source kinds. Each kind knows
// whether the configuration holds what it needs and how to build itself, so
// adding a source is one entry in kinds plus its implementation package, and
// nothing else in the app switches on MEDIA_SOURCE.
package mediasource

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/AaronCheng1996/sendmemes-discord-bot/config"
	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/repo"
	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/repo/httpsource"
	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/repo/localfs"
	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/repo/webapi"
)

// ErrUnknownSource is returned when MEDIA_SOURCE names no known source.
var ErrUnknownSource = errors.New("invalid MEDIA_SOURCE")

// Kind is one way of reaching a media library.
type Kind struct {
	// Name is what MEDIA_SOURCE selects it by and what it stamps on the
	// images it owns. It must be listed in entity.ManagedMediaSources.
	Name string
	// Ready reports whether cfg holds what the source needs to sync on a
	// schedule with nobody watching. A source that is not ready still builds;
	// only the sync scheduler stays off.
	Ready func(cfg *config.Config) bool
	// Build creates the source. It may reach the network (to log in).
	Build func(ctx context.Context, cfg *config.Config) (repo.MediaSource, error)
}

// kinds lists every source this build knows, in the order Names reports them.
func kinds() []Kind {
	return []Kind{
		{
			Name: entity.MediaSourcePCloud,
			Ready: func(cfg *config.Config) bool {
				return cfg.PCloud.AccessToken != "" || cfg.PCloud.Username != ""
			},
			Build: func(ctx context.Context, cfg *config.Config) (repo.MediaSource, error) {
				c := webapi.NewPCloudClient(
					cfg.PCloud.AccessToken,
					cfg.PCloud.TokenType,
					cfg.PCloud.Username,
					cfg.PCloud.Password,
					cfg.PCloud.APIEndpoint,
					cfg.PCloud.RootFolderIDs,
				)
				// Authenticate once at startup (no-op if an access token is set).
				if err := c.Login(ctx); err != nil {
					return nil, fmt.Errorf("pcloud login: %w", err)
				}

				return c, nil
			},
		},
		{
			Name: entity.MediaSourceLocal,
			// A local directory has no account, so it is always ready. The
			// pCloud check predates it and used to switch off every local
			// setup's scheduled sync.
			Ready: func(*config.Config) bool { return true },
			Build: func(_ context.Context, cfg *config.Config) (repo.MediaSource, error) {
				return localfs.New(cfg.Media.LocalRoot, cfg.HTTP.PublicURL), nil
			},
		},
		{
			Name: entity.MediaSourceHTTP,
			// Without an index there is nothing to read; with one, the
			// index answering is the whole check, made by the first sync.
			Ready: func(cfg *config.Config) bool { return strings.TrimSpace(cfg.Media.HTTPIndexURL) != "" },
			Build: func(_ context.Context, cfg *config.Config) (repo.MediaSource, error) {
				return httpsource.New(cfg.Media.HTTPIndexURL, cfg.Media.HTTPToken), nil
			},
		},
	}
}

// Lookup returns the kind called name, as config.Media.SourceName spells it.
func Lookup(name string) (Kind, bool) {
	i := slices.IndexFunc(kinds(), func(k Kind) bool { return k.Name == name })
	if i < 0 {
		return Kind{}, false
	}

	return kinds()[i], true
}

// Names lists every known source name.
func Names() []string {
	ks := kinds()

	out := make([]string, len(ks))
	for i, k := range ks {
		out[i] = k.Name
	}

	return out
}

// Selected returns the kind cfg selects, or an error naming the ones there are.
func Selected(cfg *config.Config) (Kind, error) {
	k, ok := Lookup(cfg.Media.SourceName())
	if !ok {
		return Kind{}, fmt.Errorf("%w %q (want one of %v)", ErrUnknownSource, cfg.Media.Source, Names())
	}

	return k, nil
}
