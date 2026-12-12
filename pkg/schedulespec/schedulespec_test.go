package schedulespec

import (
	"testing"
	"time"
)

func TestParse(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		wantErr bool
	}{
		{name: "duration hours", input: "6h", wantErr: false},
		{name: "duration composite", input: "1h30m", wantErr: false},
		{name: "duration minutes", input: "90m", wantErr: false},
		{name: "cron five fields", input: "0 9 * * *", wantErr: false},
		{name: "cron step", input: "*/15 * * * *", wantErr: false},
		{name: "cron descriptor daily", input: "@daily", wantErr: false},
		{name: "cron descriptor hourly", input: "@hourly", wantErr: false},
		{name: "whitespace trimmed", input: "  0 0 * * *  ", wantErr: false},
		{name: "zero duration", input: "0s", wantErr: true},
		{name: "negative duration", input: "-5m", wantErr: true},
		{name: "empty", input: "", wantErr: true},
		{name: "blank", input: "   ", wantErr: true},
		{name: "garbage", input: "not-a-schedule", wantErr: true},
		{name: "too few cron fields", input: "0 9 * *", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			spec, err := Parse(tt.input)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("Parse(%q) = nil error, want error", tt.input)
				}
				return
			}
			if err != nil {
				t.Fatalf("Parse(%q) unexpected error: %v", tt.input, err)
			}
			if spec == nil {
				t.Fatalf("Parse(%q) returned nil spec", tt.input)
			}
		})
	}
}

func TestIntervalSpecNext(t *testing.T) {
	spec, err := Parse("6h")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	base := time.Date(2026, 1, 2, 10, 0, 0, 0, time.UTC)
	got := spec.Next(base)
	want := base.Add(6 * time.Hour)
	if !got.Equal(want) {
		t.Fatalf("interval Next = %v, want %v", got, want)
	}
	// Next is always measured from the argument, so a later call moves forward.
	got2 := spec.Next(got)
	if !got2.Equal(want.Add(6 * time.Hour)) {
		t.Fatalf("interval Next(second) = %v, want %v", got2, want.Add(6*time.Hour))
	}
}

func TestDescribe(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{name: "duration hours", input: "6h", want: "every 6h"},
		{name: "duration composite", input: "1h30m", want: "every 1h30m"},
		{name: "daily at fixed time", input: "0 9 * * *", want: "at 09:00 every day"},
		{name: "fixed time zero-padded", input: "5 3 * * *", want: "at 03:05 every day"},
		{name: "weekday numeric", input: "0 9 * * 1", want: "at 09:00 every Monday"},
		{name: "weekday name", input: "30 8 * * MON", want: "at 08:30 every Monday"},
		{name: "every n minutes", input: "*/15 * * * *", want: "every 15 minutes"},
		{name: "every n hours", input: "0 */2 * * *", want: "every 2 hours"},
		{name: "descriptor daily", input: "@daily", want: "at 00:00 every day"},
		{name: "descriptor hourly", input: "@hourly", want: "every hour"},
		{name: "unrecognized cron falls back verbatim", input: "0 9 1 * *", want: "0 9 1 * *"},
		{name: "garbage falls back verbatim", input: "not-a-schedule", want: "not-a-schedule"},
		{name: "empty", input: "", want: ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Describe(tt.input)
			if got != tt.want {
				t.Fatalf("Describe(%q) = %q, want %q", tt.input, got, tt.want)
			}
		})
	}
}

func TestCronSpecNext(t *testing.T) {
	spec, err := Parse("0 9 * * *") // every day at 09:00
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	// From 08:00 the next fire is the same day at 09:00.
	base := time.Date(2026, 1, 2, 8, 0, 0, 0, time.UTC)
	got := spec.Next(base)
	want := time.Date(2026, 1, 2, 9, 0, 0, 0, time.UTC)
	if !got.Equal(want) {
		t.Fatalf("cron Next = %v, want %v", got, want)
	}
	// From 09:30 it rolls to the next day.
	base2 := time.Date(2026, 1, 2, 9, 30, 0, 0, time.UTC)
	got2 := spec.Next(base2)
	want2 := time.Date(2026, 1, 3, 9, 0, 0, 0, time.UTC)
	if !got2.Equal(want2) {
		t.Fatalf("cron Next(next day) = %v, want %v", got2, want2)
	}
}

// mustParse parses s or fails the test.
func mustParse(t *testing.T, s string) Spec {
	t.Helper()

	spec, err := Parse(s)
	if err != nil {
		t.Fatal(err)
	}

	return spec
}

// upcomingBase is a fixed instant in UTC, so cron ticks do not depend on the
// machine's zone.
func upcomingBase() time.Time { return time.Date(2026, 12, 12, 10, 30, 0, 0, time.UTC) }

func TestUpcomingDuration(t *testing.T) {
	t.Parallel()

	base := upcomingBase()
	got := Upcoming(mustParse(t, "6h"), base, 3)

	want := []time.Time{base.Add(6 * time.Hour), base.Add(12 * time.Hour), base.Add(18 * time.Hour)}
	if len(got) != len(want) {
		t.Fatalf("Upcoming(6h) = %v, want %v", got, want)
	}

	for i := range want {
		if !got[i].Equal(want[i]) {
			t.Fatalf("Upcoming(6h)[%d] = %v, want %v", i, got[i], want[i])
		}
	}
}

func TestUpcomingCron(t *testing.T) {
	t.Parallel()

	got := Upcoming(mustParse(t, "0 */12 * * *"), upcomingBase(), 2)
	if len(got) != 2 || got[0].Hour() != 12 || got[1].Hour() != 0 || got[1].Day() != 13 {
		t.Fatalf("Upcoming(0 */12 * * *) = %v, want 12:00 on the 12th then 00:00 on the 13th", got)
	}
}

// A spec that never fires again, or a count of zero, yields an empty result
// rather than zero times.
func TestUpcomingNothing(t *testing.T) {
	t.Parallel()

	if got := Upcoming(mustParse(t, "0 0 30 2 *"), upcomingBase(), 5); len(got) != 0 {
		t.Fatalf("Upcoming(February 30th) = %v, want none", got)
	}

	if got := Upcoming(mustParse(t, "6h"), upcomingBase(), 0); len(got) != 0 {
		t.Fatalf("Upcoming(n=0) = %v, want none", got)
	}
}

// Only a duration has a fixed interval; a cron schedule fires on the clock.
func TestInterval(t *testing.T) {
	t.Parallel()

	if d, ok := Interval(mustParse(t, "90m")); !ok || d != 90*time.Minute {
		t.Fatalf("Interval(90m) = %v, %v; want 1h30m, true", d, ok)
	}

	for _, s := range []string{"0 9 * * *", "@hourly", "*/5 * * * *"} {
		if d, ok := Interval(mustParse(t, s)); ok || d != 0 {
			t.Fatalf("Interval(%q) = %v, %v; want 0, false", s, d, ok)
		}
	}
}
