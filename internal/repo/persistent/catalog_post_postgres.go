package persistent

import (
	"context"
	"errors"
	"fmt"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
	"github.com/AaronCheng1996/sendmemes-discord-bot/pkg/postgres"
	sq "github.com/Masterminds/squirrel"
	"github.com/jackc/pgx/v5"
)

// CatalogPostsRepo stores which forum post an album catalog keeps for each
// album.
type CatalogPostsRepo struct {
	*postgres.Postgres
}

// NewCatalogPostsRepo creates a catalog posts repository.
func NewCatalogPostsRepo(pg *postgres.Postgres) *CatalogPostsRepo {
	return &CatalogPostsRepo{Postgres: pg}
}

func catalogPostSelect(r *CatalogPostsRepo) sq.SelectBuilder {
	return r.Builder.
		Select("channel_id", "album_id", "thread_id", "COALESCE(rule_id, 0)", "created_at", "updated_at").
		From("catalog_posts")
}

func scanCatalogPost(row pgx.Row) (entity.CatalogPost, error) {
	var p entity.CatalogPost

	err := row.Scan(&p.ChannelID, &p.AlbumID, &p.ThreadID, &p.RuleID, &p.CreatedAt, &p.UpdatedAt)

	return p, err
}

// getOne runs a query expected to match at most one post.
func (r *CatalogPostsRepo) getOne(ctx context.Context, caller string, b sq.SelectBuilder) (entity.CatalogPost, bool, error) {
	sql, args, err := b.Limit(1).ToSql()
	if err != nil {
		return entity.CatalogPost{}, false, fmt.Errorf("%s - r.Builder: %w", caller, err)
	}

	post, err := scanCatalogPost(r.Pool.QueryRow(ctx, sql, args...))
	if errors.Is(err, pgx.ErrNoRows) {
		return entity.CatalogPost{}, false, nil
	}

	if err != nil {
		return entity.CatalogPost{}, false, fmt.Errorf("%s - QueryRow: %w", caller, err)
	}

	return post, true, nil
}

// Get returns the post channelID keeps for albumID.
func (r *CatalogPostsRepo) Get(ctx context.Context, channelID string, albumID int) (entity.CatalogPost, bool, error) {
	return r.getOne(ctx, "CatalogPostsRepo - Get",
		catalogPostSelect(r).Where(sq.Eq{"channel_id": channelID, "album_id": albumID}))
}

// GetByThread returns the post whose thread is threadID.
func (r *CatalogPostsRepo) GetByThread(ctx context.Context, threadID string) (entity.CatalogPost, bool, error) {
	return r.getOne(ctx, "CatalogPostsRepo - GetByThread",
		catalogPostSelect(r).Where(sq.Eq{"thread_id": threadID}))
}

// ListByAlbum returns every post any forum keeps for albumID.
func (r *CatalogPostsRepo) ListByAlbum(ctx context.Context, albumID int) ([]entity.CatalogPost, error) {
	sql, args, err := catalogPostSelect(r).Where(sq.Eq{"album_id": albumID}).OrderBy("channel_id").ToSql()
	if err != nil {
		return nil, fmt.Errorf("CatalogPostsRepo - ListByAlbum - r.Builder: %w", err)
	}

	rows, err := r.Pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("CatalogPostsRepo - ListByAlbum - Query: %w", err)
	}
	defer rows.Close()

	posts := make([]entity.CatalogPost, 0)

	for rows.Next() {
		post, scanErr := scanCatalogPost(rows)
		if scanErr != nil {
			return nil, fmt.Errorf("CatalogPostsRepo - ListByAlbum - Scan: %w", scanErr)
		}

		posts = append(posts, post)
	}

	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("CatalogPostsRepo - ListByAlbum - rows.Err: %w", err)
	}

	return posts, nil
}

// Save records post, replacing whatever its forum kept for the album: a post
// opened again after the old one was deleted on Discord takes its place.
func (r *CatalogPostsRepo) Save(ctx context.Context, post *entity.CatalogPost) error {
	var ruleID any
	if post.RuleID > 0 {
		ruleID = post.RuleID
	}

	sql, args, err := r.Builder.
		Insert("catalog_posts").
		Columns("channel_id", "album_id", "thread_id", "rule_id").
		Values(post.ChannelID, post.AlbumID, post.ThreadID, ruleID).
		Suffix("ON CONFLICT (channel_id, album_id) DO UPDATE SET " +
			"thread_id = EXCLUDED.thread_id, rule_id = EXCLUDED.rule_id, updated_at = NOW()").
		ToSql()
	if err != nil {
		return fmt.Errorf("CatalogPostsRepo - Save - r.Builder: %w", err)
	}

	if _, err = r.Pool.Exec(ctx, sql, args...); err != nil {
		return fmt.Errorf("CatalogPostsRepo - Save - Exec: %w", err)
	}

	return nil
}

// Delete forgets the post channelID keeps for albumID.
func (r *CatalogPostsRepo) Delete(ctx context.Context, channelID string, albumID int) error {
	sql, args, err := r.Builder.
		Delete("catalog_posts").
		Where(sq.Eq{"channel_id": channelID, "album_id": albumID}).
		ToSql()
	if err != nil {
		return fmt.Errorf("CatalogPostsRepo - Delete - r.Builder: %w", err)
	}

	if _, err = r.Pool.Exec(ctx, sql, args...); err != nil {
		return fmt.Errorf("CatalogPostsRepo - Delete - Exec: %w", err)
	}

	return nil
}

// ListUnposted returns the albums in filter's scope that channelID has no post
// for. A missing album is left out, as a scheduled draw leaves it out, and so
// is an album without a live file, which would open an empty post.
func (r *CatalogPostsRepo) ListUnposted(ctx context.Context, channelID string, filter entity.AlbumPathFilter) ([]entity.Album, error) {
	sql, args, err := applyAlbumPathFilter(r.Builder.Select(albumColumns()...).From("albums"), filter).
		Where("missing_since IS NULL").
		Where("EXISTS (SELECT 1 FROM images i WHERE i.album_id = albums.id AND i.deleted_at IS NULL)").
		Where("NOT EXISTS (SELECT 1 FROM catalog_posts c WHERE c.album_id = albums.id AND c.channel_id = ?)", channelID).
		OrderBy("id ASC").
		ToSql()
	if err != nil {
		return nil, fmt.Errorf("CatalogPostsRepo - ListUnposted - r.Builder: %w", err)
	}

	rows, err := r.Pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("CatalogPostsRepo - ListUnposted - Query: %w", err)
	}
	defer rows.Close()

	albums := make([]entity.Album, 0)

	for rows.Next() {
		album, scanErr := scanAlbumRow(rows)
		if scanErr != nil {
			return nil, fmt.Errorf("CatalogPostsRepo - ListUnposted - Scan: %w", scanErr)
		}

		albums = append(albums, album)
	}

	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("CatalogPostsRepo - ListUnposted - rows.Err: %w", err)
	}

	return albums, nil
}
