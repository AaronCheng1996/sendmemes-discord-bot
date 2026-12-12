package schedulespec

import "time"

// previousSearchWindows are how far back Previous looks for a cron tick, tried
// in order. Starting small keeps a frequent schedule ("every minute") from
// walking a year of ticks; ending large still finds a yearly one.
var previousSearchWindows = []time.Duration{ //nolint:gochecknoglobals // read-only lookup table
	time.Hour,
	25 * time.Hour,
	8 * 24 * time.Hour,
	32 * 24 * time.Hour,
	367 * 24 * time.Hour,
	5 * 366 * 24 * time.Hour,
}

// Previous returns the latest fire time strictly before t: the moment the
// schedule would last have fired had it been running all along.
//
// A duration has no wall-clock phase, so for one the answer is simply t minus
// the interval. A cron schedule is searched backwards. The zero time means no
// tick was found within five years, which only an impossible cron expression
// (say, February 30th) produces.
func Previous(s Spec, t time.Time) time.Time {
	if v, ok := s.(intervalSpec); ok {
		return t.Add(-v.d)
	}

	return previousByNext(s.Next, t)
}

// previousByNext finds the last tick before t using only a forward-looking
// Next: it jumps back by a growing window until a tick lands before t, then
// walks forward to the last one that still does.
func previousByNext(next func(time.Time) time.Time, t time.Time) time.Time {
	for _, window := range previousSearchWindows {
		tick := next(t.Add(-window))
		if tick.IsZero() || !tick.Before(t) {
			continue
		}

		for {
			after := next(tick)
			if after.IsZero() || !after.Before(t) {
				return tick
			}

			tick = after
		}
	}

	return time.Time{}
}
