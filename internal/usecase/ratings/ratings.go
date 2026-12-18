// Package ratings turns reactions on the bot's posts into album ratings.
package ratings

import (
	"context"
	"fmt"
	"strings"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/repo"
	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/usecase"
)

// UseCase finds the album a post shows and rates it.
type UseCase struct {
	messages repo.RatedMessagesRepo
	catalog  repo.CatalogPostsRepo
	albums   repo.AlbumsRepo
	settings usecase.AppSettings
}

// New creates a ratings use case.
func New(messages repo.RatedMessagesRepo, catalog repo.CatalogPostsRepo, albums repo.AlbumsRepo, settings usecase.AppSettings) *UseCase {
	return &UseCase{messages: messages, catalog: catalog, albums: albums, settings: settings}
}

// Track records that messageID shows albumID.
func (uc *UseCase) Track(ctx context.Context, messageID string, albumID int) error {
	if messageID = strings.TrimSpace(messageID); messageID == "" || albumID <= 0 {
		return nil
	}
	if err := uc.messages.Track(ctx, messageID, albumID); err != nil {
		return fmt.Errorf("RatingsUseCase - Track: %w", err)
	}

	return nil
}

// React rates the album r's message shows, when it shows one and r's emoji is
// one that counts. albumID is 0 when the message shows no album.
func (uc *UseCase) React(ctx context.Context, r entity.Reaction) (albumID int, counted bool, err error) {
	albumID, found, err := uc.albumFor(ctx, r.ChannelID, r.MessageID)
	if err != nil || !found {
		return 0, false, err
	}

	s, err := uc.settings.Get(ctx)
	if err != nil {
		return albumID, false, fmt.Errorf("RatingsUseCase - React - settings: %w", err)
	}
	if !s.Options.CountsAsRating(r.EmojiName, r.EmojiID) {
		return albumID, false, nil
	}

	if err = uc.albums.IncrRating(ctx, albumID); err != nil {
		return albumID, false, fmt.Errorf("RatingsUseCase - React - IncrRating: %w", err)
	}

	return albumID, true, nil
}

// albumFor finds the album a message shows: a tracked scheduled post, or the
// first message of a catalog post. Only a forum post's first message shares
// its id with the channel it is in, so the catalog is asked about no other.
func (uc *UseCase) albumFor(ctx context.Context, channelID, messageID string) (albumID int, found bool, err error) {
	if messageID == "" {
		return 0, false, nil
	}

	albumID, found, err = uc.messages.AlbumFor(ctx, messageID)
	if err != nil || found {
		return albumID, found, err
	}

	if channelID != messageID {
		return 0, false, nil
	}

	post, found, err := uc.catalog.GetByThread(ctx, messageID)
	if err != nil {
		return 0, false, fmt.Errorf("RatingsUseCase - catalog post: %w", err)
	}

	return post.AlbumID, found, nil
}
