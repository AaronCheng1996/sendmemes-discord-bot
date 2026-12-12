package persistent_test

import (
	"context"
	"testing"
	"time"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/repo"
	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/repo/persistent"
	"github.com/stretchr/testify/require"
)

// Since keeps the runs started at or after it, in List and Count alike, and
// combines with the other filters; the zero value keeps everything.
func TestTaskRunsSince(t *testing.T) {
	t.Parallel()

	pg, _ := newTestDB(t)
	runs := persistent.NewTaskRunsRepo(pg)
	ctx := context.Background()

	base := time.Date(2026, 12, 12, 8, 0, 0, 0, time.UTC)
	insert := func(source, status string, started time.Time) {
		_, err := runs.Insert(ctx, entity.TaskRun{Source: source, Task: "t", Status: status, StartedAt: started})
		require.NoError(t, err)
	}

	insert(entity.TaskRunSourceScheduledSend, entity.TaskRunSucceeded, base.Add(-48*time.Hour))
	insert(entity.TaskRunSourceScheduledSend, entity.TaskRunFailed, base.Add(-time.Second))
	insert(entity.TaskRunSourceScheduledSend, entity.TaskRunSucceeded, base) // exactly at the bound
	insert(entity.TaskRunSourceSync, entity.TaskRunFailed, base.Add(time.Hour))
	insert(entity.TaskRunSourceScheduledSend, entity.TaskRunFailed, base.Add(2*time.Hour))

	started := func(q repo.TaskRunListQuery) []time.Time {
		t.Helper()

		items, err := runs.List(ctx, q, 0, 50)
		require.NoError(t, err)

		n, err := runs.Count(ctx, q)
		require.NoError(t, err)
		require.Len(t, items, n, "List and Count agree")

		out := make([]time.Time, len(items))
		for i := range items {
			out[i] = items[i].StartedAt.UTC()
		}

		return out
	}

	require.Len(t, started(repo.TaskRunListQuery{}), 5)

	require.Equal(t, []time.Time{base.Add(2 * time.Hour), base.Add(time.Hour), base},
		started(repo.TaskRunListQuery{Since: base}), "newest first, the bound included")

	require.Equal(t, []time.Time{base.Add(2 * time.Hour), base},
		started(repo.TaskRunListQuery{Since: base, Source: entity.TaskRunSourceScheduledSend}))

	require.Equal(t, []time.Time{base.Add(2 * time.Hour), base.Add(time.Hour)},
		started(repo.TaskRunListQuery{Since: base, Status: entity.TaskRunFailed}))

	require.Empty(t, started(repo.TaskRunListQuery{Since: base.Add(3 * time.Hour)}))
}
