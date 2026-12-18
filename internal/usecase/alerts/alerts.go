// Package alerts reports the bot's own failures to an operator channel in
// Discord, so a broken sync or an undelivered post is noticed by someone who
// can fix it rather than sitting in a log. Every alert is also published as an
// event, so a webhook can carry it anywhere else (a phone push, a chat app).
package alerts

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/usecase"
	"github.com/AaronCheng1996/sendmemes-discord-bot/pkg/logger"
)

const (
	// DefaultThrottle is how long a (source, task) stays quiet after an alert.
	// A sync failing every hour should page once, not twenty-four times.
	DefaultThrottle = 6 * time.Hour
	// queueSize bounds the alerts waiting for Discord. Past it alerts are
	// dropped with a log line: a backlog that deep means Discord is down,
	// and the bot cannot report that through Discord anyway.
	queueSize = 64
	// postTimeout bounds one delivery, so a stalled Discord request cannot
	// hold up the alerts behind it.
	postTimeout = 15 * time.Second
	// maxChannelIDLen is the longest a Discord snowflake gets.
	maxChannelIDLen = 20
)

var (
	// ErrNoChannel means neither the settings nor the env name a channel.
	ErrNoChannel = errors.New("no alert channel: set one here or DISCORD_ALERT_CHANNEL_ID")
	// ErrNoPoster means the Discord side is not wired up (yet).
	ErrNoPoster = errors.New("discord is not available to post alerts")
)

type alertKey struct{ source, task string }

// incident is one (source, task) that has failed and not yet succeeded again.
type incident struct {
	since      time.Time
	lastAlert  time.Time
	failures   int
	suppressed int
	// posted is set once a failure alert for it reached Discord; only then
	// is a recovery worth posting.
	posted bool
}

type delivery struct {
	alert entity.Alert
	key   alertKey
	// inc is the incident a failure alert belongs to, so a failure that is
	// still queued when its task recovers is dropped rather than posted late.
	inc *incident
}

// UseCase decides what to alert about and when, and hands the messages to an
// AlertPoster (the Discord bot). State is in memory: a restart forgets which
// incidents are open, which at worst repeats one alert.
type UseCase struct {
	settings   usecase.AppSettings
	envChannel string
	l          logger.Interface
	throttle   time.Duration
	now        func() time.Time
	inline     bool

	mu        sync.Mutex
	poster    usecase.AlertPoster
	publisher usecase.EventPublisher
	incidents map[alertKey]*incident

	queue chan delivery
	stop  chan struct{}
	done  chan struct{}
}

// Option configures a UseCase.
type Option func(*UseCase)

// WithClock replaces time.Now, for tests.
func WithClock(now func() time.Time) Option { return func(uc *UseCase) { uc.now = now } }

// WithThrottle replaces DefaultThrottle.
func WithThrottle(d time.Duration) Option { return func(uc *UseCase) { uc.throttle = d } }

// Inline delivers each alert in the caller's goroutine instead of a worker's,
// so tests can assert on what was posted without waiting.
func Inline() Option { return func(uc *UseCase) { uc.inline = true } }

// New creates the alerts use case. envChannel is DISCORD_ALERT_CHANNEL_ID, the
// channel used while none is stored. Unless Inline is given, a worker posts the
// alerts in order until Close.
func New(settings usecase.AppSettings, envChannel string, l logger.Interface, opts ...Option) *UseCase {
	uc := &UseCase{
		settings:   settings,
		envChannel: strings.TrimSpace(envChannel),
		l:          l,
		throttle:   DefaultThrottle,
		now:        time.Now,
		incidents:  make(map[alertKey]*incident),
	}
	for _, opt := range opts {
		opt(uc)
	}

	if !uc.inline {
		uc.queue = make(chan delivery, queueSize)
		uc.stop = make(chan struct{})
		uc.done = make(chan struct{})

		go uc.run()
	}

	return uc
}

// SetPoster attaches the Discord side. It is set after construction because
// the bot is built after the use cases it depends on.
func (uc *UseCase) SetPoster(p usecase.AlertPoster) {
	uc.mu.Lock()
	defer uc.mu.Unlock()

	uc.poster = p
}

// SetPublisher has every alert published as an event as well, whether or not
// alerts go to Discord: a webhook subscribed to them is its own opt-in.
func (uc *UseCase) SetPublisher(p usecase.EventPublisher) {
	uc.mu.Lock()
	defer uc.mu.Unlock()

	uc.publisher = p
}

// Close stops the worker. Alerts still queued are dropped.
func (uc *UseCase) Close() {
	if uc.stop == nil {
		return
	}

	close(uc.stop)
	<-uc.done
}

// Settings reports the alert configuration with the env fallback resolved.
func (uc *UseCase) Settings(ctx context.Context) (entity.AlertSettings, error) {
	s, err := uc.settings.Get(ctx)
	if err != nil {
		return entity.AlertSettings{}, fmt.Errorf("AlertsUseCase - Settings: %w", err)
	}

	return uc.resolve(&s), nil
}

// UpdateSettings stores the switch and channel; nil keeps the current value.
func (uc *UseCase) UpdateSettings(ctx context.Context, enabled *bool, channelID *string) (entity.AlertSettings, error) {
	current, err := uc.settings.Get(ctx)
	if err != nil {
		return entity.AlertSettings{}, fmt.Errorf("AlertsUseCase - UpdateSettings: %w", err)
	}

	channel := current.AlertChannelID
	if channelID != nil {
		channel = strings.TrimSpace(*channelID)
		if !validChannelID(channel) {
			return entity.AlertSettings{}, entity.ErrInvalidAlertChannel
		}
	}

	saved, err := uc.settings.SetAlerts(ctx, enabled, channel)
	if err != nil {
		return entity.AlertSettings{}, fmt.Errorf("AlertsUseCase - UpdateSettings: %w", err)
	}

	return uc.resolve(&saved), nil
}

// SendTest posts a test alert now. It ignores the enabled switch: checking the
// channel before switching alerts on is exactly what a test is for.
func (uc *UseCase) SendTest(ctx context.Context) (string, error) {
	st, err := uc.Settings(ctx)
	if err != nil {
		return "", err
	}

	if st.EffectiveChannelID == "" {
		return "", ErrNoChannel
	}

	p := uc.currentPoster()
	if p == nil {
		return "", ErrNoPoster
	}

	ctx, cancel := context.WithTimeout(ctx, postTimeout)
	defer cancel()

	alert := entity.Alert{Kind: entity.AlertTest, Source: "alerts", Task: "test", At: uc.now()}
	if err = p.PostAlert(ctx, st.EffectiveChannelID, &alert); err != nil {
		return st.EffectiveChannelID, fmt.Errorf("could not post to %s: %w", st.EffectiveChannelID, err)
	}

	return st.EffectiveChannelID, nil
}

// ObserveRun raises a failed run and resolves a succeeded one. A run still in
// progress says nothing yet.
func (uc *UseCase) ObserveRun(run *entity.TaskRun) {
	switch run.Status {
	case entity.TaskRunFailed:
		at := uc.now()
		if run.FinishedAt != nil {
			at = *run.FinishedAt
		}

		uc.Raise(&entity.Alert{
			Source:  run.Source,
			Task:    run.Task,
			Summary: run.Summary,
			Error:   run.Error,
			At:      at,
			RunID:   run.ID,
		})
	case entity.TaskRunSucceeded:
		uc.Resolve(run.Source, run.Task)
	}
}

// Raise reports a failure of (a.Source, a.Task). The first failure alerts; the
// repeats within the throttle window are counted and mentioned by the next
// alert instead.
func (uc *UseCase) Raise(a *entity.Alert) {
	alert := *a
	alert.Kind = entity.AlertFailure
	alert.Throttle = uc.throttle

	if alert.At.IsZero() {
		alert.At = uc.now()
	}

	key := alertKey{a.Source, a.Task}
	now := uc.now()

	uc.mu.Lock()

	inc := uc.incidents[key]
	if inc == nil {
		inc = &incident{since: alert.At}
		uc.incidents[key] = inc
	}

	inc.failures++

	if !inc.lastAlert.IsZero() && now.Sub(inc.lastAlert) < uc.throttle {
		inc.suppressed++

		uc.mu.Unlock()

		return
	}

	inc.lastAlert = now
	alert.Suppressed, inc.suppressed = inc.suppressed, 0
	alert.Since, alert.Failures = inc.since, inc.failures

	uc.mu.Unlock()

	uc.dispatch(&delivery{alert: alert, key: key, inc: inc})
}

// Resolve closes the incident of (source, task), posting a recovery when its
// failure was announced. A task that was never failing costs one map lookup,
// which is why every successful run can call it.
func (uc *UseCase) Resolve(source, task string) {
	key := alertKey{source, task}

	uc.mu.Lock()

	inc := uc.incidents[key]
	if inc == nil {
		uc.mu.Unlock()

		return
	}

	delete(uc.incidents, key)

	posted := inc.posted

	uc.mu.Unlock()

	if !posted {
		return
	}

	uc.dispatch(&delivery{key: key, alert: entity.Alert{
		Kind:     entity.AlertRecovered,
		Source:   source,
		Task:     task,
		At:       uc.now(),
		Since:    inc.since,
		Failures: inc.failures,
	}})
}

func (uc *UseCase) dispatch(d *delivery) {
	if uc.inline {
		uc.deliver(d)

		return
	}

	select {
	case uc.queue <- *d:
	default:
		uc.l.Warn("alerts: queue full, dropped the %s alert for %s/%s", d.alert.Kind, d.alert.Source, d.alert.Task)
	}
}

func (uc *UseCase) run() {
	defer close(uc.done)

	for {
		select {
		case d := <-uc.queue:
			uc.deliver(&d)
		case <-uc.stop:
			return
		}
	}
}

// deliver publishes one alert as an event and posts it to the channel in
// force, if alerts are on.
func (uc *UseCase) deliver(d *delivery) {
	if d.inc != nil && !uc.isOpen(d.key, d.inc) {
		return // recovered while queued
	}

	ctx, cancel := context.WithTimeout(context.Background(), postTimeout)
	defer cancel()

	published := uc.publish(ctx, &d.alert)
	posted := uc.post(ctx, &d.alert)

	if d.inc != nil && (posted || published) {
		uc.mu.Lock()
		defer uc.mu.Unlock()

		d.inc.posted = true
	}
}

// publish hands the alert to the event outbox; false when there is none.
func (uc *UseCase) publish(ctx context.Context, a *entity.Alert) bool {
	uc.mu.Lock()
	p := uc.publisher
	uc.mu.Unlock()

	if p == nil {
		return false
	}

	typ := entity.EventAlertRaised
	if a.Kind == entity.AlertRecovered {
		typ = entity.EventAlertRecovered
	}

	p.Publish(ctx, typ, map[string]any{
		"source": a.Source, "task": a.Task, "summary": a.Summary, "error": a.Error,
		"at": a.At, "since": a.Since, "failures": a.Failures, "suppressed": a.Suppressed, "run_id": a.RunID,
	})

	return true
}

// post sends the alert to Discord; false when it did not go out.
func (uc *UseCase) post(ctx context.Context, a *entity.Alert) bool {
	st, err := uc.Settings(ctx)
	if err != nil {
		uc.l.Error(fmt.Errorf("alerts: %w", err))

		return false
	}

	p := uc.currentPoster()
	if !st.Enabled || st.EffectiveChannelID == "" || p == nil {
		return false
	}

	if err = p.PostAlert(ctx, st.EffectiveChannelID, a); err != nil {
		uc.l.Error(fmt.Errorf("alerts: posting the %s alert for %s/%s to %s: %w",
			a.Kind, a.Source, a.Task, st.EffectiveChannelID, err))

		return false
	}

	return true
}

func (uc *UseCase) isOpen(key alertKey, inc *incident) bool {
	uc.mu.Lock()
	defer uc.mu.Unlock()

	return uc.incidents[key] == inc
}

func (uc *UseCase) currentPoster() usecase.AlertPoster {
	uc.mu.Lock()
	defer uc.mu.Unlock()

	return uc.poster
}

// resolve folds the stored settings and the env fallback into what the API
// reports. A switch that was never set reads as on.
func (uc *UseCase) resolve(s *entity.AppSettings) entity.AlertSettings {
	out := entity.AlertSettings{
		Enabled:      s.AlertsEnabled == nil || *s.AlertsEnabled,
		ChannelID:    s.AlertChannelID,
		EnvChannelID: uc.envChannel,
		Source:       entity.AlertSourceNone,
	}

	switch {
	case out.ChannelID != "":
		out.Source, out.EffectiveChannelID = entity.AlertSourceSettings, out.ChannelID
	case out.EnvChannelID != "":
		out.Source, out.EffectiveChannelID = entity.AlertSourceEnv, out.EnvChannelID
	}

	return out
}

// validChannelID accepts an empty id (fall back to env) or a snowflake.
func validChannelID(id string) bool {
	if len(id) > maxChannelIDLen {
		return false
	}

	for _, r := range id {
		if r < '0' || r > '9' {
			return false
		}
	}

	return true
}
