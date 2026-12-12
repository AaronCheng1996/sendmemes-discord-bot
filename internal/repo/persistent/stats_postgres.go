package persistent

import (
	"context"
	"fmt"
	"sort"
	"time"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
	"github.com/AaronCheng1996/sendmemes-discord-bot/pkg/postgres"
	sq "github.com/Masterminds/squirrel"
	"github.com/jackc/pgx/v5"
)

// StatsRepo runs the dashboard's aggregate queries. They read albums, images
// and task_runs together, which is why they live here rather than on any one
// table's repository.
type StatsRepo struct {
	*postgres.Postgres
}

// NewStatsRepo creates a new stats repository.
func NewStatsRepo(pg *postgres.Postgres) *StatsRepo {
	return &StatsRepo{Postgres: pg}
}

// liveAlbums is the "folder still exists" predicate. Unqualified, so it fits
// both the plain albums queries and the join below, which aliases nothing it
// would clash with.
const liveAlbums = "missing_since IS NULL"

// statsFolderExpr is an album's folder path: its source path with the
// slashes at either end trimmed, or StatsFolderNone for an album no sync has
// recorded a path for. The use case rolls these up to a chartable depth.
const statsFolderExpr = "COALESCE(NULLIF(btrim(COALESCE(a.source_path, ''), '/'), ''), ?)"

// Library counts albums and files in one round trip.
func (r *StatsRepo) Library(ctx context.Context) (entity.LibraryTotals, error) {
	sql, args, err := r.Builder.
		Select().
		Column("(SELECT COUNT(*) FROM albums WHERE "+liveAlbums+")").
		Column("(SELECT COUNT(*) FROM albums WHERE missing_since IS NOT NULL)").
		Column("COUNT(*) FILTER (WHERE deleted_at IS NULL AND kind = ?)", entity.MediaKindImage).
		Column("COUNT(*) FILTER (WHERE deleted_at IS NULL AND kind = ?)", entity.MediaKindVideo).
		Column("COALESCE(SUM(size_bytes) FILTER (WHERE deleted_at IS NULL), 0)::bigint").
		Column("COUNT(*) FILTER (WHERE deleted_at IS NOT NULL)").
		From("images").
		ToSql()
	if err != nil {
		return entity.LibraryTotals{}, fmt.Errorf("StatsRepo - Library - r.Builder: %w", err)
	}

	var t entity.LibraryTotals
	if err = r.Pool.QueryRow(ctx, sql, args...).Scan(
		&t.Albums, &t.MissingAlbums, &t.Images, &t.Videos, &t.Bytes, &t.DeletedFiles,
	); err != nil {
		return entity.LibraryTotals{}, fmt.Errorf("StatsRepo - Library - QueryRow: %w", err)
	}

	return t, nil
}

// Folders totals live albums and their live files per album folder path. The
// use case rolls those paths up to the level worth charting. The join keeps an
// album with no live files (it still counts as an album) and drops deleted
// files before they can be counted.
func (r *StatsRepo) Folders(ctx context.Context) ([]entity.FolderStats, error) {
	sql, args, err := r.Builder.
		Select().
		Column(statsFolderExpr+" AS folder", entity.StatsFolderNone).
		Column("COUNT(DISTINCT a.id)").
		Column("COUNT(i.id) FILTER (WHERE i.kind = ?)", entity.MediaKindImage).
		Column("COUNT(i.id) FILTER (WHERE i.kind = ?)", entity.MediaKindVideo).
		Column("COALESCE(SUM(i.size_bytes), 0)::bigint").
		From("albums a").
		LeftJoin("images i ON i.album_id = a.id AND i.deleted_at IS NULL").
		Where("a."+liveAlbums).
		GroupBy("1").
		OrderBy("COUNT(i.id) DESC", "1 ASC").
		ToSql()
	if err != nil {
		return nil, fmt.Errorf("StatsRepo - Folders - r.Builder: %w", err)
	}

	rows, err := r.Pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("StatsRepo - Folders - Query: %w", err)
	}
	defer rows.Close()

	folders := make([]entity.FolderStats, 0)

	for rows.Next() {
		var f entity.FolderStats
		if err = rows.Scan(&f.Path, &f.Albums, &f.Images, &f.Videos, &f.Bytes); err != nil {
			return nil, fmt.Errorf("StatsRepo - Folders - Scan: %w", err)
		}

		folders = append(folders, f)
	}

	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("StatsRepo - Folders - rows.Err: %w", err)
	}

	return folders, nil
}

// statsDayExpr renders a timestamptz column as its calendar date in the zone
// bound to the placeholder.
func statsDayExpr(column string) string {
	return "to_char(" + column + " AT TIME ZONE ?::text, 'YYYY-MM-DD')"
}

// dailySeries collects per-day rows from several aggregates, keyed by date.
type dailySeries map[string]*entity.DailyStats

// day returns date's row, creating it on first use.
func (s dailySeries) day(date string) *entity.DailyStats {
	if d, ok := s[date]; ok {
		return d
	}

	d := &entity.DailyStats{Date: date}
	s[date] = d

	return d
}

// sorted returns the rows oldest first.
func (s dailySeries) sorted() []entity.DailyStats {
	out := make([]entity.DailyStats, 0, len(s))
	for _, d := range s {
		out = append(out, *d)
	}

	sort.Slice(out, func(i, j int) bool { return out[i].Date < out[j].Date })

	return out
}

// Daily merges two per-day aggregates, new files and task runs, into one
// sparse series. Bucketing happens in SQL so a busy day costs one row, not one
// per file.
func (r *StatsRepo) Daily(ctx context.Context, since time.Time, tz string) ([]entity.DailyStats, error) {
	series := dailySeries{}

	if err := r.dailyMedia(ctx, since, tz, series); err != nil {
		return nil, fmt.Errorf("StatsRepo - Daily - media: %w", err)
	}

	if err := r.dailyRuns(ctx, since, tz, series); err != nil {
		return nil, fmt.Errorf("StatsRepo - Daily - runs: %w", err)
	}

	return series.sorted(), nil
}

// dailyMedia counts live files by the day they arrived.
func (r *StatsRepo) dailyMedia(ctx context.Context, since time.Time, tz string, series dailySeries) error {
	sql, args, err := r.Builder.
		Select().
		Column(statsDayExpr("created_at"), tz).
		Column("COUNT(*) FILTER (WHERE kind = ?)", entity.MediaKindImage).
		Column("COUNT(*) FILTER (WHERE kind = ?)", entity.MediaKindVideo).
		From("images").
		Where("deleted_at IS NULL").
		Where(sq.GtOrEq{"created_at": since}).
		GroupBy("1").
		ToSql()
	if err != nil {
		return fmt.Errorf("r.Builder: %w", err)
	}

	return r.scanDaily(ctx, sql, args, func(rows pgx.Rows) error {
		var (
			date           string
			images, videos int
		)
		if scanErr := rows.Scan(&date, &images, &videos); scanErr != nil {
			return scanErr
		}

		d := series.day(date)
		d.NewImages, d.NewVideos = images, videos

		return nil
	})
}

// dailyRuns counts task runs by the day they started: scheduled sends that
// succeeded, every sync run, and every failure from any source.
func (r *StatsRepo) dailyRuns(ctx context.Context, since time.Time, tz string, series dailySeries) error {
	sql, args, err := r.Builder.
		Select().
		Column(statsDayExpr("started_at"), tz).
		Column("COUNT(*) FILTER (WHERE source = ? AND status = ?)", entity.TaskRunSourceScheduledSend, entity.TaskRunSucceeded).
		Column("COUNT(*) FILTER (WHERE source = ?)", entity.TaskRunSourceSync).
		Column("COUNT(*) FILTER (WHERE status = ?)", entity.TaskRunFailed).
		From("task_runs").
		Where(sq.GtOrEq{"started_at": since}).
		GroupBy("1").
		ToSql()
	if err != nil {
		return fmt.Errorf("r.Builder: %w", err)
	}

	return r.scanDaily(ctx, sql, args, func(rows pgx.Rows) error {
		var (
			date                 string
			sends, syncs, failed int
		)
		if scanErr := rows.Scan(&date, &sends, &syncs, &failed); scanErr != nil {
			return scanErr
		}

		d := series.day(date)
		d.ScheduledSends, d.SyncRuns, d.FailedRuns = sends, syncs, failed

		return nil
	})
}

// scanDaily runs one per-day aggregate and hands each row to scan.
func (r *StatsRepo) scanDaily(ctx context.Context, sql string, args []any, scan func(pgx.Rows) error) error {
	rows, err := r.Pool.Query(ctx, sql, args...)
	if err != nil {
		return fmt.Errorf("query: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		if err = scan(rows); err != nil {
			return fmt.Errorf("scan: %w", err)
		}
	}

	if err = rows.Err(); err != nil {
		return fmt.Errorf("rows.Err: %w", err)
	}

	return nil
}

// albumStatSelect is the projection both album rankings share.
func (r *StatsRepo) albumStatSelect() sq.SelectBuilder {
	return r.Builder.
		Select("id", "name", "COALESCE(positive_rating, 0)", albumMediaCountExpr, "last_sent_at").
		From("albums").
		Where(liveAlbums)
}

// TopRated returns the rated albums, highest first; ties go to the lower id.
// Unrated albums are left out: a leaderboard of zeros says nothing.
func (r *StatsRepo) TopRated(ctx context.Context, limit int) ([]entity.AlbumStat, error) {
	return r.albumStats(ctx, "TopRated", limit, r.albumStatSelect().
		Where("positive_rating > 0").
		OrderBy("positive_rating DESC", "id ASC"))
}

// LeastRecentlySent returns the albums the schedule has neglected longest:
// never-sent ones first, then by oldest send.
func (r *StatsRepo) LeastRecentlySent(ctx context.Context, limit int) ([]entity.AlbumStat, error) {
	return r.albumStats(ctx, "LeastRecentlySent", limit, r.albumStatSelect().
		OrderBy("last_sent_at ASC NULLS FIRST", "id ASC"))
}

// albumStats runs one album ranking, capped at limit rows. A limit of 0 or
// less asks for nothing.
func (r *StatsRepo) albumStats(ctx context.Context, caller string, limit int, b sq.SelectBuilder) ([]entity.AlbumStat, error) {
	if limit <= 0 {
		return []entity.AlbumStat{}, nil
	}

	sql, args, err := b.Suffix("LIMIT ?", limit).ToSql()
	if err != nil {
		return nil, fmt.Errorf("StatsRepo - %s - r.Builder: %w", caller, err)
	}

	rows, err := r.Pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("StatsRepo - %s - Query: %w", caller, err)
	}
	defer rows.Close()

	out := make([]entity.AlbumStat, 0)

	for rows.Next() {
		var a entity.AlbumStat
		if err = rows.Scan(&a.AlbumID, &a.AlbumName, &a.PositiveRating, &a.MediaCount, &a.LastSentAt); err != nil {
			return nil, fmt.Errorf("StatsRepo - %s - Scan: %w", caller, err)
		}

		out = append(out, a)
	}

	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("StatsRepo - %s - rows.Err: %w", caller, err)
	}

	return out, nil
}

// SendModes counts live albums per send mode.
func (r *StatsRepo) SendModes(ctx context.Context) (map[string]int, error) {
	sql, args, err := r.Builder.
		Select("send_mode", "COUNT(*)").
		From("albums").
		Where(liveAlbums).
		GroupBy("send_mode").
		ToSql()
	if err != nil {
		return nil, fmt.Errorf("StatsRepo - SendModes - r.Builder: %w", err)
	}

	rows, err := r.Pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("StatsRepo - SendModes - Query: %w", err)
	}
	defer rows.Close()

	modes := map[string]int{}

	for rows.Next() {
		var (
			mode string
			n    int
		)
		if err = rows.Scan(&mode, &n); err != nil {
			return nil, fmt.Errorf("StatsRepo - SendModes - Scan: %w", err)
		}

		modes[mode] = n
	}

	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("StatsRepo - SendModes - rows.Err: %w", err)
	}

	return modes, nil
}
