package admin

import (
	"context"
	"strings"
	"time"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
	"github.com/AaronCheng1996/sendmemes-discord-bot/pkg/schedulespec"
)

const (
	// defaultPreviewRuns is how many upcoming fire times a preview lists when
	// the caller does not say; maxPreviewRuns caps what it may ask for.
	defaultPreviewRuns = 5
	maxPreviewRuns     = 20
	// maxPreviewCandidates caps the albums a rule preview lists. The odds are
	// computed over the whole pool either way; this only trims the listing.
	maxPreviewCandidates = 20
)

// clampPreviewRuns maps a requested count onto 1..maxPreviewRuns, treating
// anything below 1 (including "not given") as the default.
func clampPreviewRuns(n int) int {
	if n < 1 {
		return defaultPreviewRuns
	}

	return min(n, maxPreviewRuns)
}

// PreviewSchedule reports whether interval parses, how it reads, and its next
// count fire times as if it started now. A bad interval is a normal answer, not
// an error: the rule editor calls this on every keystroke.
func (uc *UseCase) PreviewSchedule(interval string, count int) entity.SchedulePreview {
	interval = strings.TrimSpace(interval)

	spec, err := schedulespec.Parse(interval)
	if err != nil {
		return entity.SchedulePreview{Error: err.Error(), NextRuns: []time.Time{}}
	}

	return entity.SchedulePreview{
		Valid:       true,
		Description: schedulespec.Describe(interval),
		NextRuns:    schedulespec.Upcoming(spec, previewNow(), clampPreviewRuns(count)),
	}
}

// previewNow is the instant previews count from, whole seconds so a duration
// schedule's next runs do not carry the request's nanoseconds.
func previewNow() time.Time {
	return time.Now().Truncate(time.Second)
}

// PreviewRule shows what a delivery rule will do next. Any rule with a
// send_interval gets its upcoming fire times; a scheduled rule also gets the
// history window its next draw skips and the albums that draw could pick, with
// the odds its selection gives them. Event rules report only how many albums
// their filter covers.
func (uc *UseCase) PreviewRule(ctx context.Context, id int64, count int) (entity.RulePreview, error) {
	rule, err := uc.rules.Get(ctx, id)
	if err != nil {
		return entity.RulePreview{}, err
	}

	selection := ruleSelection(&rule)

	out := entity.RulePreview{
		RuleID:      rule.ID,
		TriggerType: rule.TriggerType,
		Selection:   selection,
		NextRuns:    []time.Time{},
		Recent:      []entity.RecentSend{},
		Candidates:  []entity.DrawCandidate{},
	}

	// Keyed on the interval rather than the trigger type, so any trigger that
	// fires on a schedule is covered without this having to know its name. A
	// scheduled rule always has one; an empty one is worth reporting.
	if strings.TrimSpace(rule.SendInterval) != "" || rule.TriggerType == entity.TriggerScheduled {
		schedule := uc.PreviewSchedule(rule.SendInterval, count)
		out.NextRuns = schedule.NextRuns
		out.IntervalError = schedule.Error
	}

	if rule.TriggerType != entity.TriggerScheduled {
		// Nothing is drawn, so there is no window or pool to show — only the
		// scope the rule watches.
		plan, perr := uc.imagesUC.PlanScheduledDraw(ctx, 0, rule.AlbumFilter, selection, "")
		if perr != nil {
			return entity.RulePreview{}, perr
		}

		out.AlbumsInScope = plan.InScope

		if rule.TriggerType == entity.TriggerCatalog && uc.catalog != nil {
			unposted, cerr := uc.catalog.Unposted(ctx, rule.ChannelID, rule.AlbumFilter)
			if cerr != nil {
				return entity.RulePreview{}, cerr
			}

			out.CatalogUnposted = len(unposted)
		}

		return out, nil
	}

	plan, err := uc.planRuleDraw(ctx, &rule)
	if err != nil {
		return entity.RulePreview{}, err
	}

	out.AlbumsInScope = plan.InScope
	out.EligibleAlbums = plan.Eligible()
	out.Recent = append(out.Recent, plan.Recent...)
	out.Candidates = append(out.Candidates, topCandidates(&plan, maxPreviewCandidates)...)

	return out, nil
}

// ruleSelection is the selection a rule's draw uses: its own, or uniform when
// it has none stored.
func ruleSelection(rule *entity.DeliveryRule) entity.AlbumSelection {
	if rule.Selection == "" {
		return entity.SelectionUniform
	}

	return rule.Selection
}

// planRuleDraw is what a scheduled rule's next draw decides before it rolls
// the dice: the history window it skips and each album's chance. The rule
// preview and the overview's "likely next" both show it.
func (uc *UseCase) planRuleDraw(ctx context.Context, rule *entity.DeliveryRule) (entity.DrawPlan, error) {
	return uc.imagesUC.PlanScheduledDraw(ctx, rule.HistorySize, rule.AlbumFilter, ruleSelection(rule), rule.SendMode)
}

// topCandidates returns the n albums a plan most likely picks, most likely
// first (the order the plan keeps its pool in).
func topCandidates(plan *entity.DrawPlan, n int) []entity.DrawCandidate {
	return plan.Pool[:min(len(plan.Pool), n)]
}
