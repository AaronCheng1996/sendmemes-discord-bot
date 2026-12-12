package entity_test

import (
	"testing"
	"time"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
	"github.com/stretchr/testify/require"
)

func TestParseAlbumSelection(t *testing.T) {
	t.Parallel()

	for in, want := range map[string]entity.AlbumSelection{
		"":          entity.SelectionUniform,
		"  ":        entity.SelectionUniform,
		"uniform":   entity.SelectionUniform,
		"rating":    entity.SelectionRating,
		" rating  ": entity.SelectionRating,
	} {
		got, err := entity.ParseAlbumSelection(in)
		require.NoError(t, err, in)
		require.Equal(t, want, got, in)
	}

	for _, bad := range []string{"Rating", "weighted", "random"} {
		_, err := entity.ParseAlbumSelection(bad)
		require.Error(t, err, bad)
	}
}

func TestAlbumSelectionWeight(t *testing.T) {
	t.Parallel()

	// Uniform ignores the rating, and so does the zero value a rule read
	// before the column existed would carry.
	for _, sel := range []entity.AlbumSelection{entity.SelectionUniform, ""} {
		require.InDelta(t, 1.0, sel.Weight(0), 0, sel)
		require.InDelta(t, 1.0, sel.Weight(7), 0, sel)
	}

	// Rating: 1 + max(rating, 0). A negative rating cannot push an album's
	// weight to zero (or below), so nothing in scope is ever unreachable.
	require.InDelta(t, 1.0, entity.SelectionRating.Weight(0), 0)
	require.InDelta(t, 5.0, entity.SelectionRating.Weight(4), 0)
	require.InDelta(t, 1.0, entity.SelectionRating.Weight(-3), 0)
}

func candidates() []entity.DrawCandidate {
	return []entity.DrawCandidate{
		{AlbumID: 1, AlbumName: "a", PositiveRating: 0},
		{AlbumID: 2, AlbumName: "b", PositiveRating: 3},
		{AlbumID: 3, AlbumName: "c", PositiveRating: 1},
		{AlbumID: 4, AlbumName: "d", PositiveRating: 0},
	}
}

func TestNewDrawPlanExcludesTheHistoryWindow(t *testing.T) {
	t.Parallel()

	now := time.Now()
	// Album 9 is in the window but outside this rule's scope: it must not
	// count against the rule's eligible albums.
	recent := []entity.RecentSend{{AlbumID: 2, LastSentAt: now}, {AlbumID: 9, LastSentAt: now}}

	plan := entity.NewDrawPlan(candidates(), recent, entity.SelectionUniform)

	require.Equal(t, 4, plan.InScope)
	require.False(t, plan.Fallback)
	require.Equal(t, 3, plan.Eligible())
	require.Equal(t, recent, plan.Recent)

	ids := make([]int, 0, len(plan.Pool))
	for _, c := range plan.Pool {
		ids = append(ids, c.AlbumID)
		require.InDelta(t, 1.0/3, c.Probability, 1e-12)
	}
	// Equal odds fall back to id order, so the listing is stable.
	require.Equal(t, []int{1, 3, 4}, ids)
}

func TestNewDrawPlanWeighsByRating(t *testing.T) {
	t.Parallel()

	plan := entity.NewDrawPlan(candidates(), nil, entity.SelectionRating)

	// Weights 1, 4, 2, 1 over a total of 8, most likely first.
	got := map[int]float64{}

	order := make([]int, 0, len(plan.Pool))
	for _, c := range plan.Pool {
		got[c.AlbumID] = c.Probability
		order = append(order, c.AlbumID)
	}

	require.Equal(t, []int{2, 3, 1, 4}, order)
	require.InDelta(t, 0.5, got[2], 1e-12)
	require.InDelta(t, 0.25, got[3], 1e-12)
	require.InDelta(t, 0.125, got[1], 1e-12)
	require.InDelta(t, 0.125, got[4], 1e-12)
}

func TestNewDrawPlanFallsBackWhenTheWindowCoversTheScope(t *testing.T) {
	t.Parallel()

	now := time.Now()
	recent := []entity.RecentSend{
		{AlbumID: 1, LastSentAt: now},
		{AlbumID: 2, LastSentAt: now},
		{AlbumID: 3, LastSentAt: now},
		{AlbumID: 4, LastSentAt: now},
	}

	plan := entity.NewDrawPlan(candidates(), recent, entity.SelectionRating)

	require.True(t, plan.Fallback)
	require.Equal(t, 0, plan.Eligible())
	require.Len(t, plan.Pool, 4, "the window resets: the whole scope is the pool again")
	require.InDelta(t, 0.5, plan.Pool[0].Probability, 1e-12)
}

func TestNewDrawPlanEmptyScope(t *testing.T) {
	t.Parallel()

	plan := entity.NewDrawPlan(nil, []entity.RecentSend{{AlbumID: 1}}, entity.SelectionRating)

	require.Equal(t, 0, plan.InScope)
	require.False(t, plan.Fallback, "an empty scope is not a window reset")
	require.Empty(t, plan.Pool)

	_, ok := plan.Pick(0.5)
	require.False(t, ok)
}

// Pick walks the cumulative distribution, so evenly spaced draws land on each
// album in proportion to its probability — exactly, with no sampling noise.
func TestDrawPlanPickFollowsTheProbabilities(t *testing.T) {
	t.Parallel()

	plan := entity.NewDrawPlan(candidates(), nil, entity.SelectionRating)

	counts := map[int]int{}

	const draws = 800
	for i := range draws {
		c, ok := plan.Pick((float64(i) + 0.5) / draws)
		require.True(t, ok)

		counts[c.AlbumID]++
	}

	require.Equal(t, map[int]int{2: 400, 3: 200, 1: 100, 4: 100}, counts)

	// r at the very top of the range still picks someone.
	last, ok := plan.Pick(0.9999999999999999)
	require.True(t, ok)
	require.Equal(t, 4, last.AlbumID)
}
