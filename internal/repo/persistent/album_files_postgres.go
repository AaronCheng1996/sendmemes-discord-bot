package persistent

import (
	"context"
	"errors"
	"fmt"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
	"github.com/AaronCheng1996/sendmemes-discord-bot/pkg/postgres"
	"github.com/jackc/pgx/v5"
)

// AlbumFilesRepo stores the sidecar files a sync carries with albums.
type AlbumFilesRepo struct {
	*postgres.Postgres
}

// NewAlbumFilesRepo -.
func NewAlbumFilesRepo(pg *postgres.Postgres) *AlbumFilesRepo {
	return &AlbumFilesRepo{Postgres: pg}
}

const albumFileColumns = "id, album_id, source, file_id, name, size, version, content, error, updated_at, deleted_at"

func scanAlbumFile(row pgx.Row) (entity.AlbumFile, error) {
	var f entity.AlbumFile
	err := row.Scan(&f.ID, &f.AlbumID, &f.Source, &f.FileID, &f.Name, &f.Size, &f.Version, &f.Content, &f.Error, &f.UpdatedAt, &f.DeletedAt)

	return f, err
}

// ListByAlbum returns an album's files by name.
func (r *AlbumFilesRepo) ListByAlbum(ctx context.Context, albumID int, withDeleted bool) ([]entity.AlbumFile, error) {
	q := `SELECT ` + albumFileColumns + ` FROM album_files WHERE album_id = $1`
	if !withDeleted {
		q += ` AND deleted_at IS NULL`
	}

	rows, err := r.Pool.Query(ctx, q+` ORDER BY name, id`, albumID)
	if err != nil {
		return nil, fmt.Errorf("AlbumFilesRepo - ListByAlbum: %w", err)
	}
	defer rows.Close()

	out := []entity.AlbumFile{}

	for rows.Next() {
		f, err := scanAlbumFile(rows)
		if err != nil {
			return nil, fmt.Errorf("AlbumFilesRepo - ListByAlbum - scan: %w", err)
		}

		out = append(out, f)
	}

	return out, rows.Err()
}

// Get returns an album's live file by name. Two live files of one name (from
// two folders merged into the album) answer with the newer.
func (r *AlbumFilesRepo) Get(ctx context.Context, albumID int, name string) (entity.AlbumFile, bool, error) {
	return r.one(ctx, "Get", `SELECT `+albumFileColumns+` FROM album_files
		WHERE album_id = $1 AND name = $2 AND deleted_at IS NULL ORDER BY updated_at DESC, id DESC LIMIT 1`, albumID, name)
}

// Find returns the row for one file of a source.
func (r *AlbumFilesRepo) Find(ctx context.Context, source string, fileID int64) (entity.AlbumFile, bool, error) {
	return r.one(ctx, "Find", `SELECT `+albumFileColumns+` FROM album_files WHERE source = $1 AND file_id = $2`, source, fileID)
}

func (r *AlbumFilesRepo) one(ctx context.Context, op, q string, args ...any) (entity.AlbumFile, bool, error) {
	f, err := scanAlbumFile(r.Pool.QueryRow(ctx, q, args...))
	if errors.Is(err, pgx.ErrNoRows) {
		return entity.AlbumFile{}, false, nil
	}

	if err != nil {
		return entity.AlbumFile{}, false, fmt.Errorf("AlbumFilesRepo - %s: %w", op, err)
	}

	return f, true, nil
}

// Upsert writes a file keyed by its source and file id.
func (r *AlbumFilesRepo) Upsert(ctx context.Context, f entity.AlbumFile) error {
	_, err := r.Pool.Exec(ctx, `
		INSERT INTO album_files (album_id, source, file_id, name, size, version, content, error)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		ON CONFLICT (source, file_id) DO UPDATE SET
			album_id = EXCLUDED.album_id, name = EXCLUDED.name, size = EXCLUDED.size,
			version = EXCLUDED.version, content = EXCLUDED.content, error = EXCLUDED.error,
			updated_at = now(), deleted_at = NULL`,
		f.AlbumID, f.Source, f.FileID, f.Name, f.Size, f.Version, f.Content, f.Error)
	if err != nil {
		return fmt.Errorf("AlbumFilesRepo - Upsert: %w", err)
	}

	return nil
}

// SoftDeleteNotIn retires an album's files whose ids the walk did not see,
// and returns their names.
func (r *AlbumFilesRepo) SoftDeleteNotIn(ctx context.Context, albumID int, source string, fileIDs []int64) ([]string, error) {
	if fileIDs == nil {
		fileIDs = []int64{}
	}

	rows, err := r.Pool.Query(ctx, `UPDATE album_files SET deleted_at = now()
		WHERE album_id = $1 AND source = $2 AND deleted_at IS NULL AND NOT (file_id = ANY($3))
		RETURNING name`,
		albumID, source, fileIDs)
	if err != nil {
		return nil, fmt.Errorf("AlbumFilesRepo - SoftDeleteNotIn: %w", err)
	}

	names, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, fmt.Errorf("AlbumFilesRepo - SoftDeleteNotIn - CollectRows: %w", err)
	}

	return names, nil
}
