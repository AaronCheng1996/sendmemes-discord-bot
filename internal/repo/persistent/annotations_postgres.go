package persistent

import (
	"context"
	"fmt"
	"path"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
	"github.com/AaronCheng1996/sendmemes-discord-bot/pkg/postgres"
	"github.com/jackc/pgx/v5"
)

// AnnotationsRepo stores what annotation workers found on files.
type AnnotationsRepo struct {
	*postgres.Postgres
}

// NewAnnotationsRepo creates a new annotations repository.
func NewAnnotationsRepo(pg *postgres.Postgres) *AnnotationsRepo {
	return &AnnotationsRepo{Postgres: pg}
}

// annotatableFile is readableImage without its kind: a live file from a
// managed source whose album, if any, has not gone missing. Used with images
// aliased i and albums a, as readableImages joins them.
//
//nolint:gochecknoglobals // built once from the fixed list of managed sources
var annotatableFile = `i.deleted_at IS NULL AND i.source IN (` +
	sqlStringList(entity.ManagedMediaSources()) + `)` +
	` AND (a.id IS NULL OR a.missing_since IS NULL)`

const annotationColumns = `n.image_id, n.kind, n.status, n.data, n.text, n.worker, n.attempts, n.error, n.created_at, n.updated_at`

func scanAnnotations(rows pgx.Rows) ([]entity.Annotation, error) {
	defer rows.Close()

	out := []entity.Annotation{}

	for rows.Next() {
		var (
			a    entity.Annotation
			data []byte
		)

		if err := rows.Scan(&a.ImageID, &a.Kind, &a.Status, &data, &a.Text, &a.Worker,
			&a.Attempts, &a.Error, &a.CreatedAt, &a.UpdatedAt); err != nil {
			return nil, err
		}

		a.Data = data
		out = append(out, a)
	}

	return out, rows.Err()
}

// Pending returns the files a worker of kind has yet to annotate, newest
// first.
func (r *AnnotationsRepo) Pending(ctx context.Context, kind string, mediaKinds []string, limit int) ([]entity.PendingAnnotation, int, error) {
	rows, err := r.Pool.Query(ctx, `SELECT i.id, COALESCE(i.album_id, 0), COALESCE(a.name, ''), i.url, i.kind,
			COALESCE(i.size_bytes, 0), COUNT(*) OVER ()
		FROM `+readableImages+`
		LEFT JOIN image_annotations n ON n.image_id = i.id AND n.kind = $1
		WHERE `+annotatableFile+` AND i.kind = ANY($2)
			AND (n.image_id IS NULL OR (n.status = 'failed' AND n.attempts < $3))
		ORDER BY i.id DESC
		LIMIT $4`, kind, mediaKinds, entity.AnnotationMaxAttempts, limit)
	if err != nil {
		return nil, 0, fmt.Errorf("AnnotationsRepo - Pending - Query: %w", err)
	}
	defer rows.Close()

	out := []entity.PendingAnnotation{}
	total := 0

	for rows.Next() {
		var (
			p   entity.PendingAnnotation
			url string
		)

		if err = rows.Scan(&p.ImageID, &p.AlbumID, &p.AlbumName, &url, &p.Kind, &p.Size, &total); err != nil {
			return nil, 0, fmt.Errorf("AnnotationsRepo - Pending - Scan: %w", err)
		}

		p.Name = path.Base(url)
		out = append(out, p)
	}

	if err = rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("AnnotationsRepo - Pending - rows: %w", err)
	}

	return out, total, nil
}

// Save writes a worker's result. A failure counts one more attempt; a
// success keeps the count, so the dashboard still shows how hard it was.
func (r *AnnotationsRepo) Save(ctx context.Context, a *entity.Annotation) error {
	failed := 0
	if a.Status == entity.AnnotationFailed {
		failed = 1
	}

	err := r.Pool.QueryRow(ctx, `INSERT INTO image_annotations
			(image_id, kind, status, data, text, search_text, worker, attempts, error)
		VALUES ($1, $2, $3, $4::jsonb, $5, $6, $7, $8, $9)
		ON CONFLICT (image_id, kind) DO UPDATE SET
			status = EXCLUDED.status, data = EXCLUDED.data, text = EXCLUDED.text,
			search_text = EXCLUDED.search_text, worker = EXCLUDED.worker,
			attempts = image_annotations.attempts + EXCLUDED.attempts,
			error = EXCLUDED.error, updated_at = now()
		RETURNING attempts, created_at, updated_at`,
		a.ImageID, a.Kind, a.Status, string(a.Data), a.Text, a.SearchText(), a.Worker, failed, a.Error,
	).Scan(&a.Attempts, &a.CreatedAt, &a.UpdatedAt)
	if err != nil {
		return fmt.Errorf("AnnotationsRepo - Save: %w", err)
	}

	return nil
}

// ListByImage returns every annotation of one file, by kind.
func (r *AnnotationsRepo) ListByImage(ctx context.Context, imageID int) ([]entity.Annotation, error) {
	rows, err := r.Pool.Query(ctx, `SELECT `+annotationColumns+`
		FROM image_annotations n WHERE n.image_id = $1 ORDER BY n.kind`, imageID)
	if err != nil {
		return nil, fmt.Errorf("AnnotationsRepo - ListByImage - Query: %w", err)
	}

	out, err := scanAnnotations(rows)
	if err != nil {
		return nil, fmt.Errorf("AnnotationsRepo - ListByImage - Scan: %w", err)
	}

	return out, nil
}

// ListByAlbum returns the done annotations on an album's live files.
func (r *AnnotationsRepo) ListByAlbum(ctx context.Context, albumID int, kind string) ([]entity.Annotation, error) {
	rows, err := r.Pool.Query(ctx, `SELECT `+annotationColumns+`
		FROM image_annotations n JOIN images i ON i.id = n.image_id
		WHERE i.album_id = $1 AND i.deleted_at IS NULL AND n.status = 'done' AND ($2::text = '' OR n.kind = $2::text)
		ORDER BY i.id, n.kind`, albumID, kind)
	if err != nil {
		return nil, fmt.Errorf("AnnotationsRepo - ListByAlbum - Query: %w", err)
	}

	out, err := scanAnnotations(rows)
	if err != nil {
		return nil, fmt.Errorf("AnnotationsRepo - ListByAlbum - Scan: %w", err)
	}

	return out, nil
}

// Kinds reports how far each kind has got.
func (r *AnnotationsRepo) Kinds(ctx context.Context) ([]entity.AnnotationKindStatus, error) {
	rows, err := r.Pool.Query(ctx, `SELECT kind,
			COUNT(*) FILTER (WHERE status = 'done'),
			COUNT(*) FILTER (WHERE status = 'failed'),
			COUNT(*) FILTER (WHERE status = 'failed' AND attempts >= $1),
			MAX(updated_at)
		FROM image_annotations GROUP BY kind ORDER BY kind`, entity.AnnotationMaxAttempts)
	if err != nil {
		return nil, fmt.Errorf("AnnotationsRepo - Kinds - Query: %w", err)
	}
	defer rows.Close()

	out := []entity.AnnotationKindStatus{}

	for rows.Next() {
		var k entity.AnnotationKindStatus
		if err = rows.Scan(&k.Kind, &k.Done, &k.Failed, &k.GivenUp, &k.UpdatedAt); err != nil {
			return nil, fmt.Errorf("AnnotationsRepo - Kinds - Scan: %w", err)
		}

		out = append(out, k)
	}

	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("AnnotationsRepo - Kinds - rows: %w", err)
	}

	return out, nil
}

// Reset drops a kind's annotations, or only its failed ones.
func (r *AnnotationsRepo) Reset(ctx context.Context, kind string, failedOnly bool) (int64, error) {
	q := `DELETE FROM image_annotations WHERE kind = $1`
	if failedOnly {
		q += ` AND status = 'failed'`
	}

	tag, err := r.Pool.Exec(ctx, q, kind)
	if err != nil {
		return 0, fmt.Errorf("AnnotationsRepo - Reset: %w", err)
	}

	return tag.RowsAffected(), nil
}
