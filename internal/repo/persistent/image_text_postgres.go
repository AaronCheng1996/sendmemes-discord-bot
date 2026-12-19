package persistent

import (
	"context"
	"errors"
	"fmt"
	"path"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
	"github.com/AaronCheng1996/sendmemes-discord-bot/pkg/postgres"
	"github.com/jackc/pgx/v5"
)

// ImageTextsRepo stores the text the OCR sidecar reads off each picture.
type ImageTextsRepo struct {
	*postgres.Postgres
}

// NewImageTextsRepo creates a new image texts repository.
func NewImageTextsRepo(pg *postgres.Postgres) *ImageTextsRepo {
	return &ImageTextsRepo{Postgres: pg}
}

// readableImages is the FROM clause every query here starts from, and
// readableImage the predicate that goes with it: live pictures from a managed
// media source whose album, if they have one, has not gone missing. Anything
// else the reader could not open, or the viewer would not show.
const readableImages = `images i LEFT JOIN albums a ON a.id = i.album_id`

//nolint:gochecknoglobals // built once from the fixed list of managed sources
var readableImage = `i.deleted_at IS NULL AND i.kind = 'image' AND i.source IN (` +
	sqlStringList(entity.ManagedMediaSources()) + `)` +
	` AND (a.id IS NULL OR a.missing_since IS NULL)`

const (
	// stillToRead holds for a picture with no row yet, or one that failed with
	// attempts left. Used with image_texts aliased t, LEFT JOINed.
	stillToRead = `(t.image_id IS NULL OR (t.status = 'failed' AND NOT t.edited AND t.attempts < $1))`
)

const imageTextColumns = `image_id, status, text, text_hant, engine, attempts, error, edited, created_at, updated_at`

func scanImageText(row pgx.Row) (entity.ImageText, error) {
	var t entity.ImageText

	err := row.Scan(&t.ImageID, &t.Status, &t.Text, &t.TextHant, &t.Engine,
		&t.Attempts, &t.Error, &t.Edited, &t.CreatedAt, &t.UpdatedAt)

	return t, err
}

// Pending returns up to limit pictures still to read, newest first, so new
// arrivals become searchable before the backlog is done, and how many wait in
// all.
func (r *ImageTextsRepo) Pending(ctx context.Context, limit int) ([]entity.PendingImageText, int, error) {
	if limit <= 0 {
		limit = 100
	}

	sql := `SELECT i.id, i.url, COUNT(*) OVER ()
		FROM ` + readableImages + `
		LEFT JOIN image_texts t ON t.image_id = i.id
		WHERE ` + readableImage + ` AND ` + stillToRead + `
		ORDER BY i.id DESC
		LIMIT $2`

	rows, err := r.Pool.Query(ctx, sql, entity.ImageTextMaxAttempts, limit)
	if err != nil {
		return nil, 0, fmt.Errorf("ImageTextsRepo - Pending - Query: %w", err)
	}
	defer rows.Close()

	var (
		out   []entity.PendingImageText
		total int
	)

	for rows.Next() {
		var (
			p   entity.PendingImageText
			url string
		)

		if err = rows.Scan(&p.ImageID, &url, &total); err != nil {
			return nil, 0, fmt.Errorf("ImageTextsRepo - Pending - Scan: %w", err)
		}

		p.Name = path.Base(url)
		out = append(out, p)
	}

	if err = rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("ImageTextsRepo - Pending - rows: %w", err)
	}

	return out, total, nil
}

// Save upserts the reader's result and counts the attempt. A row a person
// corrected is never overwritten.
func (r *ImageTextsRepo) Save(ctx context.Context, t *entity.ImageText) (bool, error) {
	tag, err := r.Pool.Exec(ctx, `
		INSERT INTO image_texts (image_id, status, text, text_hant, search_text, engine, error, attempts)
		VALUES ($1, $2, $3, $4, $5, $6, $7, 1)
		ON CONFLICT (image_id) DO UPDATE SET
			status = EXCLUDED.status,
			text = EXCLUDED.text,
			text_hant = EXCLUDED.text_hant,
			search_text = EXCLUDED.search_text,
			engine = EXCLUDED.engine,
			error = EXCLUDED.error,
			attempts = image_texts.attempts + 1,
			updated_at = now()
		WHERE NOT image_texts.edited`,
		t.ImageID, t.Status, t.Text, t.TextHant, t.SearchText(), t.Engine, t.Error)
	if err != nil {
		return false, fmt.Errorf("ImageTextsRepo - Save - Exec: %w", err)
	}

	return tag.RowsAffected() == 1, nil
}

// SaveEdited stores text a person typed. It replaces both renderings: the
// person's text is the truth now, in whichever script they wrote it.
func (r *ImageTextsRepo) SaveEdited(ctx context.Context, imageID int, text string) (entity.ImageText, error) {
	edited := entity.ImageText{ImageID: imageID, Text: text}

	row := r.Pool.QueryRow(ctx, `
		INSERT INTO image_texts (image_id, status, text, search_text, engine, edited)
		VALUES ($1, 'done', $2, $3, $4, true)
		ON CONFLICT (image_id) DO UPDATE SET
			status = 'done',
			text = EXCLUDED.text,
			text_hant = '',
			search_text = EXCLUDED.search_text,
			engine = EXCLUDED.engine,
			error = '',
			edited = true,
			updated_at = now()
		RETURNING `+imageTextColumns,
		imageID, text, edited.SearchText(), entity.ImageTextEngineManual)

	out, err := scanImageText(row)
	if err != nil {
		return entity.ImageText{}, fmt.Errorf("ImageTextsRepo - SaveEdited - Scan: %w", err)
	}

	return out, nil
}

// Get returns one picture's row.
func (r *ImageTextsRepo) Get(ctx context.Context, imageID int) (entity.ImageText, error) {
	out, err := scanImageText(r.Pool.QueryRow(ctx,
		`SELECT `+imageTextColumns+` FROM image_texts WHERE image_id = $1`, imageID))
	if errors.Is(err, pgx.ErrNoRows) {
		return entity.ImageText{}, entity.ErrImageTextNotFound
	}

	if err != nil {
		return entity.ImageText{}, fmt.Errorf("ImageTextsRepo - Get - Scan: %w", err)
	}

	return out, nil
}

// Status counts how far the reader has got through the readable pictures.
func (r *ImageTextsRepo) Status(ctx context.Context) (entity.ImageTextStatus, error) {
	var s entity.ImageTextStatus

	err := r.Pool.QueryRow(ctx, `
		SELECT
			COUNT(*),
			COUNT(*) FILTER (WHERE t.status = 'done'),
			COUNT(*) FILTER (WHERE t.status = 'done' AND t.text <> ''),
			COUNT(*) FILTER (WHERE t.status = 'failed' AND NOT t.edited AND t.attempts < $1),
			COUNT(*) FILTER (WHERE t.status = 'failed' AND t.attempts >= $1),
			COUNT(*) FILTER (WHERE t.edited),
			COUNT(*) FILTER (WHERE `+stillToRead+`)
		FROM `+readableImages+`
		LEFT JOIN image_texts t ON t.image_id = i.id
		WHERE `+readableImage, entity.ImageTextMaxAttempts).
		Scan(&s.Images, &s.Done, &s.WithText, &s.Failed, &s.GivenUp, &s.Edited, &s.Pending)
	if err != nil {
		return entity.ImageTextStatus{}, fmt.Errorf("ImageTextsRepo - Status - Scan: %w", err)
	}

	return s, nil
}

// Reset deletes rows so the reader picks their pictures up again. Corrected
// rows always survive.
func (r *ImageTextsRepo) Reset(ctx context.Context, failedOnly bool) (int64, error) {
	sql := `DELETE FROM image_texts WHERE NOT edited`
	if failedOnly {
		sql += ` AND status = 'failed'`
	}

	tag, err := r.Pool.Exec(ctx, sql)
	if err != nil {
		return 0, fmt.Errorf("ImageTextsRepo - Reset - Exec: %w", err)
	}

	return tag.RowsAffected(), nil
}

// ResetImages deletes the rows of the given pictures so the reader reads them
// again, whatever their status. Corrected rows survive here too: a person's
// fix is only replaced by another person's.
func (r *ImageTextsRepo) ResetImages(ctx context.Context, imageIDs []int) (int64, error) {
	if len(imageIDs) == 0 {
		return 0, nil
	}

	tag, err := r.Pool.Exec(ctx, `DELETE FROM image_texts WHERE NOT edited AND image_id = ANY($1)`, imageIDs)
	if err != nil {
		return 0, fmt.Errorf("ImageTextsRepo - ResetImages - Exec: %w", err)
	}

	return tag.RowsAffected(), nil
}

// Search returns the pictures in albums whose text contains the query, which
// the caller has already normalised, newest first.
func (r *ImageTextsRepo) Search(ctx context.Context, normalizedQuery string, offset, limit int) ([]entity.ImageTextHit, int, error) {
	pattern := escapeILikePattern(normalizedQuery)
	if pattern == "" {
		return nil, 0, nil
	}

	if limit <= 0 {
		limit = 50
	}

	if offset < 0 {
		offset = 0
	}

	// What annotation workers wrote is searchable too. A picture matched by
	// both answers once, with the text read off it.
	matches := `(SELECT image_id, text, 0 AS pri FROM image_texts WHERE status = 'done' AND search_text LIKE $1
		UNION ALL
		SELECT image_id, text, 1 FROM image_annotations WHERE status = 'done' AND search_text LIKE $1) t`
	where := `WHERE i.album_id IS NOT NULL AND ` + readableImage
	from := `FROM ` + matches + ` JOIN ` + readableImages + ` ON i.id = t.image_id `

	var total int
	if err := r.Pool.QueryRow(ctx, `SELECT COUNT(DISTINCT i.id) `+from+where, pattern).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("ImageTextsRepo - Search - Count: %w", err)
	}

	if total == 0 {
		return nil, 0, nil
	}

	rows, err := r.Pool.Query(ctx,
		`SELECT DISTINCT ON (i.id) i.id, i.album_id, t.text `+from+where+` ORDER BY i.id DESC, t.pri OFFSET $2 LIMIT $3`,
		pattern, offset, limit)
	if err != nil {
		return nil, 0, fmt.Errorf("ImageTextsRepo - Search - Query: %w", err)
	}
	defer rows.Close()

	var out []entity.ImageTextHit

	for rows.Next() {
		var h entity.ImageTextHit
		if err = rows.Scan(&h.ImageID, &h.AlbumID, &h.Text); err != nil {
			return nil, 0, fmt.Errorf("ImageTextsRepo - Search - Scan: %w", err)
		}

		out = append(out, h)
	}

	if err = rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("ImageTextsRepo - Search - rows: %w", err)
	}

	return out, total, nil
}
