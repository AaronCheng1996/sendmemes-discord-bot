package schedulespec

import (
	"testing"
	"time"
)

func TestPrevious(t *testing.T) {
	t.Parallel()

	// Local wall-clock times, because cron evaluates in the process's zone.
	at := func(month time.Month, day, hour, minute int) time.Time {
		return time.Date(2026, month, day, hour, minute, 0, 0, time.Local)
	}

	tests := []struct {
		name string
		spec string
		t    time.Time
		want time.Time
	}{
		{"duration is one interval back", "6h", at(12, 12, 9, 0), at(12, 12, 3, 0)},
		{"daily cron, just after the tick", "0 9 * * *", at(12, 12, 9, 0).Add(time.Second), at(12, 12, 9, 0)},
		// Strictly before: at the tick itself, the previous one is a day earlier.
		{"daily cron, exactly at the tick", "0 9 * * *", at(12, 12, 9, 0), at(12, 11, 9, 0)},
		{"daily cron, mid-afternoon", "0 9 * * *", at(12, 12, 15, 30), at(12, 12, 9, 0)},
		{"every minute", "* * * * *", at(12, 12, 9, 0).Add(30 * time.Second), at(12, 12, 9, 0)},
		{"weekly cron reaches back days", "0 9 * * 1", at(12, 12, 9, 0), at(12, 7, 9, 0)},
		{"monthly cron reaches back weeks", "0 0 1 * *", at(12, 12, 0, 0), at(12, 1, 0, 0)},
		{"irregular weekdays", "0 9 * * 1,4", at(12, 10, 9, 0), at(12, 7, 9, 0)},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			spec, err := Parse(tt.spec)
			if err != nil {
				t.Fatalf("Parse(%q): %v", tt.spec, err)
			}

			if got := Previous(spec, tt.t); !got.Equal(tt.want) {
				t.Fatalf("Previous(%q, %s) = %s, want %s", tt.spec, tt.t, got, tt.want)
			}
		})
	}
}

func TestPreviousImpossibleCron(t *testing.T) {
	t.Parallel()

	spec, err := Parse("0 0 30 2 *") // February 30th never comes
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}

	if got := Previous(spec, time.Now()); !got.IsZero() {
		t.Fatalf("Previous = %s, want the zero time", got)
	}
}
