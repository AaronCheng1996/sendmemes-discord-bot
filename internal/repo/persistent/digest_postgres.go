package persistent

import (
	"context"
	"fmt"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/repo"
	"github.com/AaronCheng1996/sendmemes-discord-bot/pkg/postgres"
	sq "github.com/Masterminds/squirrel"
	"github.com/jackc/pgx/v5"
)

// DigestRepo answers what a digest rule reports, straight from the albums and
// images tables. Nothing about a digest is stored: the tables already date every
// album and file, so a period can be read back at any time.
type DigestRepo struct {
	*postgres.Postgres
}

// NewDigestRepo creates a digest repository.
func NewDigestRepo(pg *postgres.Postgres) *DigestRepo {
	return &DigestRepo{Postgres: pg}
}

// Column expressions shared by the digest queries. Every query aliases albums
// as a and images as i; albumPathPredicate's bare source_path resolves to a
// because images has no column of that name.
const (
	digestImagesCol  = "COUNT(i.id) FILTER (WHERE i.kind = 'image')"
	digestVideosCol  = "COUNT(i.id) FILTER (WHERE i.kind = 'video')"
	digestTotalCol   = "COUNT(*) OVER ()"
	digestLiveAlbums = "a.missing_since IS NULL"
)

// Summarize reads one period of one rule's scope in four queries: the albums
// created in it, the existing albums that grew in it, the totals, and the top
// rated. They are not wrapped in a transaction — a digest is a recap, and a
// file landing between two of the reads changes nothing anyone would notice.
func (r *DigestRepo) Summarize(ctx context.Context, q *repo.DigestQuery) (entity.DigestSummary, error) {
	listLimit := digestLimit(q.ListLimit, entity.DigestListLimit)
	topLimit := digestLimit(q.TopLimit, entity.DigestTopLimit)

	out := entity.DigestSummary{Since: q.Since, Until: q.Until}

	var err error
	if out.NewAlbums, out.NewAlbumCount, err = r.newAlbums(ctx, q, listLimit); err != nil {
		return entity.DigestSummary{}, err
	}

	if out.UpdatedAlbums, out.UpdatedAlbumCount, err = r.updatedAlbums(ctx, q, listLimit); err != nil {
		return entity.DigestSummary{}, err
	}

	if err := r.totals(ctx, q, &out); err != nil {
		return entity.DigestSummary{}, err
	}

	if out.TopAlbums, err = r.topAlbums(ctx, q, topLimit); err != nil {
		return entity.DigestSummary{}, err
	}

	return out, nil
}

// digestLimit is n, or fallback when n is not a usable limit.
func digestLimit(n, fallback int) uint64 {
	if n <= 0 {
		n = fallback
	}

	return uint64(n) //nolint:gosec // n is positive here
}

// newAlbums lists the albums created during the period, oldest first, each
// with the files it gained in that period. The window count rides along so one
// query yields both the capped list and how many there were in all.
func (r *DigestRepo) newAlbums(ctx context.Context, q *repo.DigestQuery, limit uint64) ([]entity.DigestAlbum, int, error) {
	b := r.Builder.
		Select("a.id", "a.name", "a.positive_rating", digestImagesCol, digestVideosCol, digestTotalCol).
		From("albums a").
		LeftJoin("images i ON i.album_id = a.id AND i.deleted_at IS NULL AND i.created_at >= ? AND i.created_at < ?",
			q.Since, q.Until).
		Where(digestLiveAlbums).
		Where("a.created_at >= ? AND a.created_at < ?", q.Since, q.Until)

	sql, args, err := applyAlbumPathFilter(b, q.Filter).
		GroupBy("a.id").
		OrderBy("a.created_at ASC", "a.id ASC").
		Limit(limit).
		ToSql()
	if err != nil {
		return nil, 0, fmt.Errorf("DigestRepo - newAlbums - r.Builder: %w", err)
	}

	return r.queryAlbumLines(ctx, "DigestRepo - newAlbums", sql, args)
}

// updatedAlbums lists the albums that existed before the period and gained
// live files during it, the busiest first.
func (r *DigestRepo) updatedAlbums(ctx context.Context, q *repo.DigestQuery, limit uint64) ([]entity.DigestAlbum, int, error) {
	b := r.Builder.
		Select("a.id", "a.name", "a.positive_rating", digestImagesCol, digestVideosCol, digestTotalCol).
		From("images i").
		Join("albums a ON a.id = i.album_id").
		Where("i.deleted_at IS NULL AND i.created_at >= ? AND i.created_at < ?", q.Since, q.Until).
		Where(digestLiveAlbums).
		Where("a.created_at < ?", q.Since)

	sql, args, err := applyAlbumPathFilter(b, q.Filter).
		GroupBy("a.id").
		OrderBy("COUNT(i.id) DESC", "a.name ASC").
		Limit(limit).
		ToSql()
	if err != nil {
		return nil, 0, fmt.Errorf("DigestRepo - updatedAlbums - r.Builder: %w", err)
	}

	return r.queryAlbumLines(ctx, "DigestRepo - updatedAlbums", sql, args)
}

// queryAlbumLines scans the album rows newAlbums and updatedAlbums share,
// returning them with the window total carried on every row.
func (r *DigestRepo) queryAlbumLines(ctx context.Context, caller, sql string, args []any) ([]entity.DigestAlbum, int, error) {
	rows, err := r.Pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, 0, fmt.Errorf("%s - Query: %w", caller, err)
	}
	defer rows.Close()

	var (
		albums []entity.DigestAlbum
		total  int
	)

	for rows.Next() {
		var a entity.DigestAlbum
		if err = rows.Scan(&a.ID, &a.Name, &a.Rating, &a.Images, &a.Videos, &total); err != nil {
			return nil, 0, fmt.Errorf("%s - Scan: %w", caller, err)
		}

		albums = append(albums, a)
	}

	if err = rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("%s - rows.Err: %w", caller, err)
	}

	return albums, total, nil
}

// totals fills the period's file counts, the scheduled sends it saw, and the
// library totals, all from one pass over the scope.
func (r *DigestRepo) totals(ctx context.Context, q *repo.DigestQuery, out *entity.DigestSummary) error {
	b := r.Builder.
		Select().
		Column("COUNT(DISTINCT a.id)").
		Column(digestImagesCol).
		Column(digestVideosCol).
		Column("COUNT(i.id) FILTER (WHERE i.kind = 'image' AND i.created_at >= ? AND i.created_at < ?)", q.Since, q.Until).
		Column("COUNT(i.id) FILTER (WHERE i.kind = 'video' AND i.created_at >= ? AND i.created_at < ?)", q.Since, q.Until).
		Column("COUNT(DISTINCT a.id) FILTER (WHERE a.last_sent_at >= ? AND a.last_sent_at < ?)", q.Since, q.Until).
		From("albums a").
		LeftJoin("images i ON i.album_id = a.id AND i.deleted_at IS NULL").
		Where(digestLiveAlbums)

	sql, args, err := applyAlbumPathFilter(b, q.Filter).ToSql()
	if err != nil {
		return fmt.Errorf("DigestRepo - totals - r.Builder: %w", err)
	}

	if err = r.Pool.QueryRow(ctx, sql, args...).Scan(
		&out.LibraryAlbums, &out.LibraryImages, &out.LibraryVideos,
		&out.NewImages, &out.NewVideos, &out.SentAlbums,
	); err != nil {
		return fmt.Errorf("DigestRepo - totals - QueryRow: %w", err)
	}

	return nil
}

// topAlbums lists the best-rated albums in scope with what they hold. Albums
// nobody has reacted to are left out: a top list of zeroes says nothing.
func (r *DigestRepo) topAlbums(ctx context.Context, q *repo.DigestQuery, limit uint64) ([]entity.DigestAlbum, error) {
	b := r.Builder.
		Select("a.id", "a.name", "a.positive_rating", digestImagesCol, digestVideosCol).
		From("albums a").
		LeftJoin("images i ON i.album_id = a.id AND i.deleted_at IS NULL").
		Where(digestLiveAlbums).
		Where(sq.Gt{"a.positive_rating": 0})

	sql, args, err := applyAlbumPathFilter(b, q.Filter).
		GroupBy("a.id").
		OrderBy("a.positive_rating DESC", "a.id ASC").
		Limit(limit).
		ToSql()
	if err != nil {
		return nil, fmt.Errorf("DigestRepo - topAlbums - r.Builder: %w", err)
	}

	rows, err := r.Pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("DigestRepo - topAlbums - Query: %w", err)
	}

	albums, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (entity.DigestAlbum, error) {
		var a entity.DigestAlbum

		scanErr := row.Scan(&a.ID, &a.Name, &a.Rating, &a.Images, &a.Videos)

		return a, scanErr
	})
	if err != nil {
		return nil, fmt.Errorf("DigestRepo - topAlbums - Scan: %w", err)
	}

	return albums, nil
}
