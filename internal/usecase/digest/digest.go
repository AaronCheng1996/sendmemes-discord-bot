// Package digest builds the recap a digest delivery rule posts: what the
// library gained since the rule last fired, and where it stands.
package digest

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/repo"
	"github.com/AaronCheng1996/sendmemes-discord-bot/pkg/schedulespec"
)

// fallbackPeriod is used when a rule's schedule yields no previous tick at all
// (an impossible cron date) — such a rule never fires on its own, so this only
// shapes what a test send shows.
const fallbackPeriod = 24 * time.Hour

// UseCase summarizes periods for digest rules and remembers when each one last
// went out, so consecutive digests cover back-to-back periods.
//
// The memory is in-process on purpose. After a restart the first digest falls
// back to the schedule's own previous tick, which is the same answer whenever
// the bot was running for the previous fire — the only case where it differs is
// a fire that was missed while the bot was down, and nothing would have been
// posted for it anyway.
type UseCase struct {
	repo repo.DigestRepo
	now  func() time.Time

	mu       sync.Mutex
	lastFire map[int64]time.Time
}

// New creates a digest use case.
func New(r repo.DigestRepo) *UseCase {
	return &UseCase{repo: r, now: time.Now, lastFire: make(map[int64]time.Time)}
}

// WithClock replaces the time source, for tests.
func (uc *UseCase) WithClock(now func() time.Time) *UseCase {
	uc.now = now

	return uc
}

// Summarize reports what rule's scope gained in the period ending now.
//
// firedAt is the schedule tick being served — the time the timer was set for,
// not when it went off — and now for an on-demand preview. The period starts at
// the rule's previous fire when this process has seen one; otherwise at the
// schedule's previous tick before firedAt, which is one interval back for a
// duration and the previous cron tick for a cron expression.
func (uc *UseCase) Summarize(ctx context.Context, rule *entity.DeliveryRule, firedAt time.Time) (entity.DigestSummary, error) {
	until := uc.now()

	since, err := uc.periodStart(rule, firedAt, until)
	if err != nil {
		return entity.DigestSummary{}, err
	}

	summary, err := uc.repo.Summarize(ctx, &repo.DigestQuery{
		Since:     since,
		Until:     until,
		Filter:    rule.AlbumFilter,
		ListLimit: entity.DigestListLimit,
		TopLimit:  entity.DigestTopLimit,
	})
	if err != nil {
		return entity.DigestSummary{}, fmt.Errorf("DigestUseCase - Summarize: %w", err)
	}

	return summary, nil
}

// MarkFired records that rule's digest went out covering up to until, so the
// next one picks up exactly there. Previews never call it: a test send must not
// shorten the period the real digest reports.
func (uc *UseCase) MarkFired(ruleID int64, until time.Time) {
	uc.mu.Lock()
	defer uc.mu.Unlock()

	uc.lastFire[ruleID] = until
}

// periodStart resolves where a digest for rule, served at firedAt and covering
// up to until, should begin.
func (uc *UseCase) periodStart(rule *entity.DeliveryRule, firedAt, until time.Time) (time.Time, error) {
	uc.mu.Lock()
	last, seen := uc.lastFire[rule.ID]
	uc.mu.Unlock()

	if seen && last.Before(until) {
		return last, nil
	}

	spec, err := schedulespec.Parse(rule.SendInterval)
	if err != nil {
		return time.Time{}, fmt.Errorf("digest rule %d has an invalid send_interval: %w", rule.ID, err)
	}

	since := schedulespec.Previous(spec, firedAt)
	if since.IsZero() || !since.Before(until) {
		since = until.Add(-fallbackPeriod)
	}

	return since, nil
}
