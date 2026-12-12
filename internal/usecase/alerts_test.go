package usecase_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/repo"
	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/usecase"
	alertsuc "github.com/AaronCheng1996/sendmemes-discord-bot/internal/usecase/alerts"
	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/usecase/taskruns"
	"github.com/AaronCheng1996/sendmemes-discord-bot/pkg/logger"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

var (
	errDiscordForbidden = errors.New("HTTP 403 Forbidden")
	errNetworkDown      = errors.New("network down")
)

// alertSettingsStore is the settings row the alerts use case reads and writes.
type alertSettingsStore struct {
	usecase.AppSettings

	mu sync.Mutex
	s  entity.AppSettings
}

func (f *alertSettingsStore) Get(context.Context) (entity.AppSettings, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	return f.s, nil
}

func (f *alertSettingsStore) SetAlerts(_ context.Context, enabled *bool, channelID string) (entity.AppSettings, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if enabled != nil {
		f.s.AlertsEnabled = enabled
	}

	f.s.AlertChannelID = channelID

	return f.s, nil
}

// alertRecorder stands in for the Discord bot.
type alertRecorder struct {
	mu     sync.Mutex
	posted []entity.Alert
	to     []string
	err    error
}

func (p *alertRecorder) PostAlert(_ context.Context, channelID string, a *entity.Alert) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.err != nil {
		return p.err
	}

	p.posted = append(p.posted, *a)
	p.to = append(p.to, channelID)

	return nil
}

func (p *alertRecorder) kinds() []string {
	p.mu.Lock()
	defer p.mu.Unlock()

	out := make([]string, 0, len(p.posted))
	for i := range p.posted {
		out = append(out, p.posted[i].Kind)
	}

	return out
}

// alertClock is a settable clock.
type alertClock struct{ t time.Time }

func (c *alertClock) now() time.Time { return c.t }

func newAlerts(t *testing.T, stored *entity.AppSettings, env string) (*alertsuc.UseCase, *alertRecorder, *alertClock) {
	t.Helper()

	clock := &alertClock{t: time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)}
	poster := &alertRecorder{}
	uc := alertsuc.New(&alertSettingsStore{s: *stored}, env, logger.New("error"),
		alertsuc.Inline(), alertsuc.WithClock(clock.now))
	uc.SetPoster(poster)

	return uc, poster, clock
}

func TestAlertSettingsResolveTheEnvFallback(t *testing.T) {
	t.Parallel()

	off := false
	tests := []struct {
		name    string
		stored  entity.AppSettings
		env     string
		want    entity.AlertSettings
		wantErr bool
	}{
		{"nothing anywhere", entity.AppSettings{}, "", entity.AlertSettings{Enabled: true, Source: "none"}, false},
		{"env only", entity.AppSettings{}, "42", entity.AlertSettings{
			Enabled: true, Source: "env", EnvChannelID: "42", EffectiveChannelID: "42",
		}, false},
		{"stored wins over env", entity.AppSettings{AlertChannelID: "7", AlertsEnabled: &off}, "42", entity.AlertSettings{
			Enabled: false, ChannelID: "7", Source: "settings", EnvChannelID: "42", EffectiveChannelID: "7",
		}, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			uc, _, _ := newAlerts(t, &tt.stored, tt.env)
			got, err := uc.Settings(context.Background())
			require.NoError(t, err)
			require.Equal(t, tt.want, got)
		})
	}
}

func TestAlertUpdateSettings(t *testing.T) {
	t.Parallel()

	uc, _, _ := newAlerts(t, &entity.AppSettings{AlertChannelID: "7"}, "42")
	ctx := context.Background()

	bad := "#general"
	_, err := uc.UpdateSettings(ctx, nil, &bad)
	require.ErrorIs(t, err, entity.ErrInvalidAlertChannel)

	// Switching off alone keeps the channel.
	off := false
	got, err := uc.UpdateSettings(ctx, &off, nil)
	require.NoError(t, err)
	require.False(t, got.Enabled)
	require.Equal(t, "7", got.ChannelID)

	// An empty channel falls back to the env var.
	empty := ""
	got, err = uc.UpdateSettings(ctx, nil, &empty)
	require.NoError(t, err)
	require.Equal(t, "env", got.Source)
	require.Equal(t, "42", got.EffectiveChannelID)
	require.False(t, got.Enabled, "the switch is kept")
}

func TestAlertThrottleAndRecovery(t *testing.T) {
	t.Parallel()

	uc, poster, clock := newAlerts(t, &entity.AppSettings{}, "42")
	fail := &entity.TaskRun{Source: "sync", Task: "scheduled", Status: entity.TaskRunFailed, Summary: "Sync failed", Error: "boom", ID: 9}

	uc.ObserveRun(fail)

	clock.t = clock.t.Add(time.Hour)

	uc.ObserveRun(fail) // within the throttle: counted, not posted
	require.Equal(t, []string{entity.AlertFailure}, poster.kinds())
	require.Equal(t, "42", poster.to[0])
	require.Equal(t, int64(9), poster.posted[0].RunID)
	require.Equal(t, alertsuc.DefaultThrottle, poster.posted[0].Throttle)

	// Another task is throttled on its own.
	uc.ObserveRun(&entity.TaskRun{Source: "backup", Task: "daily", Status: entity.TaskRunFailed})
	require.Len(t, poster.posted, 2)

	clock.t = clock.t.Add(alertsuc.DefaultThrottle)

	uc.ObserveRun(fail)
	require.Len(t, poster.posted, 3)
	require.Equal(t, 1, poster.posted[2].Suppressed, "the muted repeat is mentioned by the next alert")

	uc.ObserveRun(&entity.TaskRun{Source: "sync", Task: "scheduled", Status: entity.TaskRunSucceeded})
	require.Len(t, poster.posted, 4)
	recovered := poster.posted[3]
	require.Equal(t, entity.AlertRecovered, recovered.Kind)
	require.Equal(t, 3, recovered.Failures)

	// Recovered means closed: the next success says nothing, the next failure alerts at once.
	uc.ObserveRun(&entity.TaskRun{Source: "sync", Task: "scheduled", Status: entity.TaskRunSucceeded})
	uc.ObserveRun(fail)
	require.Equal(t, entity.AlertFailure, poster.posted[len(poster.posted)-1].Kind)
	require.Len(t, poster.posted, 5)
}

func TestAlertDisabledPostsNothingNotEvenARecovery(t *testing.T) {
	t.Parallel()

	off := false
	uc, poster, _ := newAlerts(t, &entity.AppSettings{AlertsEnabled: &off}, "42")

	uc.Raise(&entity.Alert{Source: "sync", Task: "empty scan"})
	uc.Resolve("sync", "empty scan")
	require.Empty(t, poster.posted)

	// A test ignores the switch: checking the channel first is its point.
	channel, err := uc.SendTest(context.Background())
	require.NoError(t, err)
	require.Equal(t, "42", channel)
	require.Equal(t, []string{entity.AlertTest}, poster.kinds())
}

func TestAlertSendTestFailures(t *testing.T) {
	t.Parallel()

	uc, _, _ := newAlerts(t, &entity.AppSettings{}, "")
	_, err := uc.SendTest(context.Background())
	require.ErrorIs(t, err, alertsuc.ErrNoChannel)

	uc, poster, _ := newAlerts(t, &entity.AppSettings{}, "42")
	poster.err = errDiscordForbidden
	_, err = uc.SendTest(context.Background())
	require.ErrorContains(t, err, "403")
}

func TestAlertWorkerDeliversInOrder(t *testing.T) {
	t.Parallel()

	poster := &alertRecorder{}
	uc := alertsuc.New(&alertSettingsStore{}, "42", logger.New("error"))
	uc.SetPoster(poster)

	uc.Raise(&entity.Alert{Source: "backup", Task: "daily"})
	require.Eventually(t, func() bool { return len(poster.kinds()) == 1 }, 2*time.Second, 10*time.Millisecond)

	uc.Resolve("backup", "daily")
	require.Eventually(t, func() bool { return len(poster.kinds()) == 2 }, 2*time.Second, 10*time.Millisecond)
	uc.Close()

	require.Equal(t, []string{entity.AlertFailure, entity.AlertRecovered}, poster.kinds())
}

func TestTaskRunsTellTheObserverAboutFinishedRuns(t *testing.T) {
	t.Parallel()

	ctrl := gomock.NewController(t)
	r := NewMockTaskRunsRepo(ctrl)
	uc, poster, _ := newAlerts(t, &entity.AppSettings{}, "42")
	runs := taskruns.New(r, taskruns.WithObserver(uc))

	r.EXPECT().Insert(gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, run entity.TaskRun) (entity.TaskRun, error) { return run, nil }).Times(2)

	_, err := runs.Record(context.Background(), entity.TaskRun{Source: "crawler", Task: "pass", Status: entity.TaskRunRunning})
	require.NoError(t, err)
	require.Empty(t, poster.posted, "a run in progress says nothing yet")

	_, err = runs.Record(context.Background(), entity.TaskRun{Source: "crawler", Task: "pass", Status: entity.TaskRunFailed})
	require.NoError(t, err)
	require.Equal(t, []string{entity.AlertFailure}, poster.kinds())
}

// fakeAuthSource fails or works on demand.
type fakeAuthSource struct {
	repo.MediaSource

	err error
}

func (f *fakeAuthSource) ListMedia(context.Context) ([]repo.MediaEntry, error) { return nil, f.err }

func TestWatchSourceRaisesAndResolvesAuthFailures(t *testing.T) {
	t.Parallel()

	uc, poster, _ := newAlerts(t, &entity.AppSettings{}, "42")
	src := &fakeAuthSource{err: errNetworkDown}
	watched := alertsuc.WatchSource(src, "pcloud", uc)

	_, err := watched.ListMedia(context.Background())
	require.ErrorIs(t, err, errNetworkDown)
	require.Empty(t, poster.posted, "an ordinary error is the failed run's business")

	src.err = fmt.Errorf("API error 2094: %w", repo.ErrSourceAuth)
	_, err = watched.ListMedia(context.Background())
	require.ErrorIs(t, err, repo.ErrSourceAuth)
	require.Equal(t, []string{entity.AlertFailure}, poster.kinds())
	require.Equal(t, "pcloud", poster.posted[0].Source)
	require.Equal(t, alertsuc.SourceAuthTask, poster.posted[0].Task)

	src.err = nil
	_, err = watched.ListMedia(context.Background())
	require.NoError(t, err)
	require.Equal(t, []string{entity.AlertFailure, entity.AlertRecovered}, poster.kinds())
}
