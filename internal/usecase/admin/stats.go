package admin

import (
	"context"
	"fmt"
	"strings"
	"time"
	_ "time/tzdata" // the release image is FROM scratch: no zoneinfo on disk

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
)

const (
	// defaultStatsDays is the daily series' length when the caller does not
	// say; maxStatsDays caps what it may ask for.
	defaultStatsDays = 30
	maxStatsDays     = 365
	// statsRankingLimit is how many albums each ranking lists.
	statsRankingLimit = 10
	// statsDateLayout is how a daily entry names its day.
	statsDateLayout = "2006-01-02"
)

// statsSendModes are the modes the report always lists, zero or not, so a
// chart keeps a stable set of bars.
func statsSendModes() []entity.AlbumSendMode {
	return []entity.AlbumSendMode{
		entity.AlbumSendModeRandom, entity.AlbumSendModeOrder, entity.AlbumSendModeSingle,
		entity.AlbumSendModeVideo, entity.AlbumSendModeCustom,
	}
}

// clampStatsDays maps a requested window onto 1..maxStatsDays, treating
// anything below 1 (including "not given") as the default.
func clampStatsDays(days int) int {
	if days < 1 {
		return defaultStatsDays
	}

	return min(days, maxStatsDays)
}

// statsLocation resolves tz, defaulting to UTC. It accepts IANA names only:
// "Local" means the server's own zone to Go, which neither the browser asking
// nor PostgreSQL bucketing the days would understand. Zone data comes from the
// embedded time/tzdata, because the release image has none on disk and would
// otherwise reject every zone but UTC.
func statsLocation(tz string) (*time.Location, error) {
	tz = strings.TrimSpace(tz)
	if tz == "" {
		return time.UTC, nil
	}

	if strings.EqualFold(tz, "local") {
		return nil, fmt.Errorf("%w: %q", entity.ErrInvalidTimeZone, tz)
	}

	loc, err := time.LoadLocation(tz)
	if err != nil {
		return nil, fmt.Errorf("%w: %q", entity.ErrInvalidTimeZone, tz)
	}

	return loc, nil
}

// GetStats builds the dashboard's overview: library totals, the split by
// top-level folder, a daily activity series of days days ending today in tz,
// two album rankings and the send-mode mix.
func (uc *UseCase) GetStats(ctx context.Context, days int, tz string) (entity.StatsReport, error) {
	days = clampStatsDays(days)

	loc, err := statsLocation(tz)
	if err != nil {
		return entity.StatsReport{}, err
	}

	now := time.Now()
	local := now.In(loc)
	// Midnight that starts the oldest day in the window, in the caller's zone.
	since := time.Date(local.Year(), local.Month(), local.Day()-(days-1), 0, 0, 0, 0, loc)

	out := entity.StatsReport{GeneratedAt: now.UTC(), Days: days, TZ: loc.String()}

	if out.Library, err = uc.stats.Library(ctx); err != nil {
		return entity.StatsReport{}, err
	}

	if out.Folders, err = uc.stats.Folders(ctx); err != nil {
		return entity.StatsReport{}, err
	}

	sparse, err := uc.stats.Daily(ctx, since, loc.String())
	if err != nil {
		return entity.StatsReport{}, err
	}

	out.Daily = fillDays(sparse, since, days)

	if out.TopRated, err = uc.stats.TopRated(ctx, statsRankingLimit); err != nil {
		return entity.StatsReport{}, err
	}

	if out.LeastRecentlySent, err = uc.stats.LeastRecentlySent(ctx, statsRankingLimit); err != nil {
		return entity.StatsReport{}, err
	}

	modes, err := uc.stats.SendModes(ctx)
	if err != nil {
		return entity.StatsReport{}, err
	}

	out.SendModes = fillSendModes(modes)

	return out, nil
}

// fillDays lays the sparse per-day rows onto exactly days consecutive dates
// starting at since, zero-filling the days with no activity. A row outside
// the window (there should be none) is dropped rather than lengthening it.
func fillDays(sparse []entity.DailyStats, since time.Time, days int) []entity.DailyStats {
	byDate := make(map[string]entity.DailyStats, len(sparse))
	for _, d := range sparse {
		byDate[d.Date] = d
	}

	out := make([]entity.DailyStats, 0, days)

	for i := range days {
		// AddDate on the zone's own calendar, so a DST change cannot skip or
		// repeat a date.
		date := since.AddDate(0, 0, i).Format(statsDateLayout)
		d := byDate[date]
		d.Date = date
		out = append(out, d)
	}

	return out
}

// fillSendModes lists every known mode, zero when no album uses it, and keeps
// any other mode the database reports.
func fillSendModes(counts map[string]int) map[string]int {
	out := make(map[string]int, len(counts))
	for _, mode := range statsSendModes() {
		out[string(mode)] = 0
	}

	for mode, n := range counts {
		out[mode] = n
	}

	return out
}
