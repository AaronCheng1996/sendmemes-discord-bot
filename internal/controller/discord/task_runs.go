// The durable run log from the bot's side: recording a finished run, best
// effort, and sweeping rows past their retention window.

package discord

import (
	"context"
	"fmt"
	"time"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
)

// taskRunSweepInterval is how often expired run rows are swept. The retention
// window is measured in weeks, so a sweep a few times a day is plenty; running
// it more often would only add queries.
const taskRunSweepInterval = 6 * time.Hour

// runTaskRunRetention drops run rows past their retention window. Without it
// the table grows without bound — a crawler reporting every pass is exactly the
// client that would fill it.
func (b *Bot) runTaskRunRetention() {
	if b.runsUC == nil {
		return
	}
	sweep := func() {
		n, err := b.runsUC.Prune(context.Background())
		if err != nil {
			b.l.Error(fmt.Errorf("runTaskRunRetention: %w", err))
			return
		}
		if n > 0 {
			b.vlog("task run retention: pruned %d expired run(s)", n)
		}
	}

	// Sweep once at startup: an instance that only runs for a few hours a day
	// would otherwise never reach a tick.
	sweep()

	ticker := time.NewTicker(taskRunSweepInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			sweep()
		case <-b.stopCh:
			return
		}
	}
}

// recordRun appends one finished run to the durable log. Recording is
// best-effort by design: a database hiccup must not turn a successful send into
// a failure, so it is logged and swallowed.
func (b *Bot) recordRun(ctx context.Context, run *entity.TaskRun) {
	if b.runsUC == nil {
		return
	}
	if _, err := b.runsUC.Record(ctx, *run); err != nil {
		b.l.Error(fmt.Errorf("recordRun %s/%q: %w", run.Source, run.Task, err))
	}
}

// errText renders an error for a run row, empty when there was none.
func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
