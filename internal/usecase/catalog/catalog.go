// Package catalog implements the album catalog use case: remembering which
// forum post a catalog rule keeps for each album.
package catalog

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/repo"
)

// ErrInvalidPost is returned for a post the catalog could never find again.
var ErrInvalidPost = errors.New("invalid catalog post")

// UseCase tracks album catalog posts.
type UseCase struct {
	repo repo.CatalogPostsRepo
}

// New creates a catalog use case.
func New(r repo.CatalogPostsRepo) *UseCase {
	return &UseCase{repo: r}
}

// Post returns the post channelID keeps for albumID.
func (uc *UseCase) Post(ctx context.Context, channelID string, albumID int) (entity.CatalogPost, bool, error) {
	return uc.repo.Get(ctx, strings.TrimSpace(channelID), albumID)
}

// PostByThread returns the post whose thread is threadID.
func (uc *UseCase) PostByThread(ctx context.Context, threadID string) (entity.CatalogPost, bool, error) {
	threadID = strings.TrimSpace(threadID)
	if threadID == "" {
		return entity.CatalogPost{}, false, nil
	}

	return uc.repo.GetByThread(ctx, threadID)
}

// PostsForAlbum returns every post any forum keeps for albumID.
func (uc *UseCase) PostsForAlbum(ctx context.Context, albumID int) ([]entity.CatalogPost, error) {
	return uc.repo.ListByAlbum(ctx, albumID)
}

// Remember records an opened post. A post without its forum, album or thread
// could never be found again, so it is refused rather than stored.
func (uc *UseCase) Remember(ctx context.Context, post *entity.CatalogPost) error {
	clean := *post
	clean.ChannelID = strings.TrimSpace(clean.ChannelID)
	clean.ThreadID = strings.TrimSpace(clean.ThreadID)

	if clean.ChannelID == "" || clean.ThreadID == "" || clean.AlbumID <= 0 {
		return fmt.Errorf("%w: it needs a channel, an album and a thread (got %q, %d, %q)",
			ErrInvalidPost, clean.ChannelID, clean.AlbumID, clean.ThreadID)
	}

	return uc.repo.Save(ctx, &clean)
}

// Forget drops the post channelID keeps for albumID.
func (uc *UseCase) Forget(ctx context.Context, channelID string, albumID int) error {
	return uc.repo.Delete(ctx, strings.TrimSpace(channelID), albumID)
}

// Unposted returns the albums in filter's scope that channelID has no post for.
func (uc *UseCase) Unposted(ctx context.Context, channelID string, filter entity.AlbumPathFilter) ([]entity.Album, error) {
	return uc.repo.ListUnposted(ctx, strings.TrimSpace(channelID), filter)
}
