package discord

import (
	"strings"
	"testing"
	"time"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
)

func TestAlertEmbedFailure(t *testing.T) {
	t.Parallel()

	a := &entity.Alert{
		Kind: entity.AlertFailure, Source: "backup", Task: "daily",
		Summary: "pg_dump failed", Error: "connection refused ```oops```",
		At: time.Date(2026, 12, 12, 4, 0, 0, 0, time.UTC), RunID: 12, Suppressed: 2, Throttle: 6 * time.Hour,
	}
	e := alertEmbed(a, time.UTC)

	if e.Title != "⚠️ Failed: backup · daily" || e.Color != embedColorAlertFailure {
		t.Fatalf("title/color = %q/%#x", e.Title, e.Color)
	}

	if !strings.HasPrefix(e.Description, "pg_dump failed\n```\nconnection refused '''oops'''\n```") {
		t.Errorf("description should quote the error in one intact code block:\n%s", e.Description)
	}

	want := "Run #12 · failed 2 times more since the last alert · repeats muted for 6h; a recovery notice follows when it works again"
	if e.Footer == nil || e.Footer.Text != want {
		t.Errorf("footer = %+v, want %q", e.Footer, want)
	}

	if e.Timestamp != "2026-12-12T04:00:00Z" {
		t.Errorf("timestamp = %q", e.Timestamp)
	}
}

func TestAlertEmbedRecoveredAndTest(t *testing.T) {
	t.Parallel()

	rec := alertEmbed(&entity.Alert{
		Kind: entity.AlertRecovered, Source: "pcloud", Task: "auth", Failures: 3,
		Since: time.Date(2026, 12, 11, 22, 5, 0, 0, time.UTC),
	}, time.UTC)
	if rec.Title != "✅ Recovered: pcloud · auth" || rec.Description != "Working again after 3 failures since 12/11 22:05." {
		t.Errorf("recovered = %q / %q", rec.Title, rec.Description)
	}

	if test := alertEmbed(&entity.Alert{Kind: entity.AlertTest}, time.UTC); test.Color != embedColorAlertTest {
		t.Errorf("test alert color = %#x", test.Color)
	}
}

func TestShortDuration(t *testing.T) {
	t.Parallel()

	for d, want := range map[time.Duration]string{
		6 * time.Hour:    "6h",
		90 * time.Minute: "1h30m",
		45 * time.Minute: "45m",
		30 * time.Second: "30s",
	} {
		if got := shortDuration(d); got != want {
			t.Errorf("shortDuration(%v) = %q, want %q", d, got, want)
		}
	}
}
