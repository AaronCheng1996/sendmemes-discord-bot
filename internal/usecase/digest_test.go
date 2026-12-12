package usecase_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/repo"
	digestuc "github.com/AaronCheng1996/sendmemes-discord-bot/internal/usecase/digest"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

var errDigestRepoDown = errors.New("db down")

// digestClock is "now" for the digest tests: a Saturday at 09:00:30 local
// time, half a minute after a daily 09:00 tick.
func digestClock() time.Time {
	return time.Date(2026, 12, 12, 9, 0, 30, 0, time.Local)
}

// expectDigestQuery has repo expect one Summarize and returns a pointer to
// the query it received.
func expectDigestQuery(r *MockDigestRepo) *repo.DigestQuery {
	var got repo.DigestQuery

	r.EXPECT().Summarize(gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, q *repo.DigestQuery) (entity.DigestSummary, error) {
			got = *q

			return entity.DigestSummary{Since: q.Since, Until: q.Until}, nil
		})

	return &got
}

func TestDigestFirstFireDurationGoesOneIntervalBack(t *testing.T) {
	t.Parallel()

	ctrl := gomock.NewController(t)
	r := NewMockDigestRepo(ctrl)
	uc := digestuc.New(r).WithClock(digestClock)
	got := expectDigestQuery(r)

	filter := entity.AlbumPathFilter{Mode: entity.AlbumFilterExclude, Paths: []string{"Crawler"}}
	rule := entity.DeliveryRule{ID: 1, TriggerType: entity.TriggerDigest, SendInterval: "24h", AlbumFilter: filter}
	firedAt := digestClock().Add(-30 * time.Second)

	_, err := uc.Summarize(context.Background(), &rule, firedAt)
	require.NoError(t, err)
	require.Equal(t, firedAt.Add(-24*time.Hour), got.Since)
	require.Equal(t, digestClock(), got.Until)
	require.Equal(t, filter, got.Filter, "the rule's album scope must reach the query")
	require.Equal(t, entity.DigestListLimit, got.ListLimit)
	require.Equal(t, entity.DigestTopLimit, got.TopLimit)
}

func TestDigestFirstFireCronGoesBackToPreviousTick(t *testing.T) {
	t.Parallel()

	ctrl := gomock.NewController(t)
	r := NewMockDigestRepo(ctrl)
	uc := digestuc.New(r).WithClock(digestClock)
	got := expectDigestQuery(r)

	// Mondays and Thursdays at 09:00. Serving Thursday the 10th's tick, the
	// period reaches back to Monday's, not one fixed interval.
	rule := entity.DeliveryRule{ID: 2, TriggerType: entity.TriggerDigest, SendInterval: "0 9 * * 1,4"}
	thursday := time.Date(2026, 12, 10, 9, 0, 0, 0, time.Local)

	_, err := uc.Summarize(context.Background(), &rule, thursday)
	require.NoError(t, err)
	require.Equal(t, time.Date(2026, 12, 7, 9, 0, 0, 0, time.Local), got.Since, "back to Monday's tick")
}

func TestDigestPreviewCoversSinceTheLastTick(t *testing.T) {
	t.Parallel()

	ctrl := gomock.NewController(t)
	r := NewMockDigestRepo(ctrl)
	afternoon := func() time.Time { return time.Date(2026, 12, 12, 15, 0, 0, 0, time.Local) }
	uc := digestuc.New(r).WithClock(afternoon)
	got := expectDigestQuery(r)

	// A preview is served "now": for a daily 09:00 digest that is everything
	// since this morning's tick, which is what the next digest would start from.
	rule := entity.DeliveryRule{ID: 3, TriggerType: entity.TriggerDigest, SendInterval: "0 9 * * *"}
	_, err := uc.Summarize(context.Background(), &rule, afternoon())
	require.NoError(t, err)
	require.Equal(t, time.Date(2026, 12, 12, 9, 0, 0, 0, time.Local), got.Since)
	require.Equal(t, afternoon(), got.Until)
}

func TestDigestPicksUpWhereTheLastFireEnded(t *testing.T) {
	t.Parallel()

	ctrl := gomock.NewController(t)
	r := NewMockDigestRepo(ctrl)
	uc := digestuc.New(r).WithClock(digestClock)

	rule := entity.DeliveryRule{ID: 4, TriggerType: entity.TriggerDigest, SendInterval: "24h"}
	lastFire := digestClock().Add(-36 * time.Hour)
	uc.MarkFired(rule.ID, lastFire)

	got := expectDigestQuery(r)
	_, err := uc.Summarize(context.Background(), &rule, digestClock())
	require.NoError(t, err)
	require.Equal(t, lastFire, got.Since, "consecutive digests must cover back-to-back periods")

	// Another rule's fire does not move this one.
	other := expectDigestQuery(r)
	_, err = uc.Summarize(context.Background(), &entity.DeliveryRule{ID: 5, SendInterval: "24h"}, digestClock())
	require.NoError(t, err)
	require.Equal(t, digestClock().Add(-24*time.Hour), other.Since)
}

func TestDigestImpossibleScheduleFallsBackToADay(t *testing.T) {
	t.Parallel()

	ctrl := gomock.NewController(t)
	r := NewMockDigestRepo(ctrl)
	uc := digestuc.New(r).WithClock(digestClock)
	got := expectDigestQuery(r)

	rule := entity.DeliveryRule{ID: 6, SendInterval: "0 0 30 2 *"} // February 30th
	_, err := uc.Summarize(context.Background(), &rule, digestClock())
	require.NoError(t, err)
	require.Equal(t, digestClock().Add(-24*time.Hour), got.Since)
}

func TestDigestErrors(t *testing.T) {
	t.Parallel()

	ctrl := gomock.NewController(t)
	r := NewMockDigestRepo(ctrl)
	uc := digestuc.New(r).WithClock(digestClock)

	// A broken interval is reported before any query runs.
	_, err := uc.Summarize(context.Background(), &entity.DeliveryRule{ID: 7, SendInterval: "whenever"}, digestClock())
	require.Error(t, err)

	r.EXPECT().Summarize(gomock.Any(), gomock.Any()).Return(entity.DigestSummary{}, errDigestRepoDown)
	_, err = uc.Summarize(context.Background(), &entity.DeliveryRule{ID: 7, SendInterval: "6h"}, digestClock())
	require.ErrorIs(t, err, errDigestRepoDown)
}
