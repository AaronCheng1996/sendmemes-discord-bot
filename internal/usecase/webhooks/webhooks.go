// Package webhooks posts events to outside URLs: each webhook is a cursor
// into the event outbox, advanced as deliveries succeed, so a receiver that
// was down gets what it missed, in order, once it is back.
package webhooks

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/repo"
	"github.com/AaronCheng1996/sendmemes-discord-bot/pkg/logger"
)

const (
	// tick is how often the dispatcher looks for work when nothing wakes it.
	tick = 15 * time.Second
	// pruneEvery is how often old events are swept.
	pruneEvery = time.Hour
	// batch is how many events one webhook is sent per pass.
	batch = 50
	// postTimeout bounds one delivery.
	postTimeout = 10 * time.Second
	// alertAfter is how many failures in a row raise an operator alert.
	alertAfter = 5
	// baseBackoff and maxBackoff bound the wait after a failure: 30 s,
	// doubling, at most an hour.
	baseBackoff = 30 * time.Second
	maxBackoff  = time.Hour
	// alertSource is the source operator alerts about webhooks carry.
	alertSource = "webhook"
)

// errRejected means the receiver answered, but not with a 2xx.
var errRejected = errors.New("the receiver rejected the delivery")

// EventSource is the part of the event outbox the dispatcher reads.
type EventSource interface {
	After(ctx context.Context, after int64, types []entity.EventType, limit int) ([]entity.Event, error)
	LatestID(ctx context.Context) (int64, error)
	Published() <-chan struct{}
	Prune(ctx context.Context) (int64, error)
}

// Alerter is told when a webhook keeps failing and when it recovers.
type Alerter interface {
	Raise(a *entity.Alert)
	Resolve(source, task string)
}

// UseCase manages webhooks and delivers to them.
type UseCase struct {
	repo   repo.WebhooksRepo
	events EventSource
	alerts Alerter
	client *http.Client
	l      logger.Interface
	now    func() time.Time

	// deliverMu keeps a dashboard edit from writing a webhook's delivery
	// state while a pass is advancing it.
	deliverMu sync.Mutex
}

// Option configures a UseCase.
type Option func(*UseCase)

// WithClient replaces the HTTP client, for tests.
func WithClient(c *http.Client) Option { return func(uc *UseCase) { uc.client = c } }

// WithClock replaces time.Now, for tests.
func WithClock(now func() time.Time) Option { return func(uc *UseCase) { uc.now = now } }

// New creates the webhooks use case. alerts may be nil.
func New(r repo.WebhooksRepo, events EventSource, alerts Alerter, l logger.Interface, opts ...Option) *UseCase {
	uc := &UseCase{
		repo: r, events: events, alerts: alerts, l: l, now: time.Now,
		client: &http.Client{Timeout: postTimeout},
	}
	for _, opt := range opts {
		opt(uc)
	}

	return uc
}

// List returns every webhook.
func (uc *UseCase) List(ctx context.Context) ([]entity.Webhook, error) {
	hooks, err := uc.repo.List(ctx)
	if err != nil {
		return nil, fmt.Errorf("WebhooksUseCase - List: %w", err)
	}

	return hooks, nil
}

// Create makes a webhook that starts at the newest event, so it is sent what
// happens from now on rather than the past month.
func (uc *UseCase) Create(ctx context.Context, in entity.WebhookInput) (entity.Webhook, string, error) {
	hook := entity.Webhook{Enabled: true}
	if err := in.Apply(&hook); err != nil {
		return entity.Webhook{}, "", err
	}

	secret, err := entity.NewWebhookSecret()
	if err != nil {
		return entity.Webhook{}, "", err
	}

	hook.Secret = secret

	if hook.Cursor, err = uc.events.LatestID(ctx); err != nil {
		return entity.Webhook{}, "", fmt.Errorf("WebhooksUseCase - Create: %w", err)
	}

	saved, err := uc.repo.Create(ctx, hook)
	if err != nil {
		return entity.Webhook{}, "", fmt.Errorf("WebhooksUseCase - Create: %w", err)
	}

	return saved, secret, nil
}

// Update changes a webhook. An edit also clears its failure backoff, so the
// next pass tries it at once: the edit was most likely the fix.
func (uc *UseCase) Update(
	ctx context.Context, id int64, in entity.WebhookInput, rotateSecret bool,
) (saved entity.Webhook, secret string, found bool, err error) {
	uc.deliverMu.Lock()
	defer uc.deliverMu.Unlock()

	hook, found, err := uc.repo.Get(ctx, id)
	if err != nil || !found {
		return entity.Webhook{}, "", found, err
	}

	if aerr := in.Apply(&hook); aerr != nil {
		return entity.Webhook{}, "", true, aerr
	}

	if rotateSecret {
		if secret, err = entity.NewWebhookSecret(); err != nil {
			return entity.Webhook{}, "", true, err
		}

		hook.Secret = secret
	}

	saved, err = uc.repo.Update(ctx, hook)
	if err != nil {
		return entity.Webhook{}, "", true, fmt.Errorf("WebhooksUseCase - Update: %w", err)
	}

	if saved.Failures > 0 || saved.NextAttemptAt != nil {
		saved.Failures, saved.NextAttemptAt = 0, nil
		if err = uc.repo.SaveDelivery(ctx, &saved); err != nil {
			return entity.Webhook{}, "", true, fmt.Errorf("WebhooksUseCase - Update: %w", err)
		}
	}

	return saved, secret, true, nil
}

// Delete removes a webhook.
func (uc *UseCase) Delete(ctx context.Context, id int64) (bool, error) {
	uc.deliverMu.Lock()
	defer uc.deliverMu.Unlock()

	found, err := uc.repo.Delete(ctx, id)
	if err != nil {
		return false, fmt.Errorf("WebhooksUseCase - Delete: %w", err)
	}

	return found, nil
}

// Test posts a webhook.ping now. It leaves the delivery state alone: a test
// says whether the receiver answers, not where the queue is.
func (uc *UseCase) Test(ctx context.Context, id int64) (status int, found bool, err error) {
	hook, found, err := uc.repo.Get(ctx, id)
	if err != nil || !found {
		return 0, found, err
	}

	data, err := json.Marshal(map[string]any{"webhook_id": hook.ID, "webhook_name": hook.Name})
	if err != nil {
		return 0, true, fmt.Errorf("WebhooksUseCase - Test: %w", err)
	}

	status, err = uc.post(ctx, &hook, &entity.Event{Type: entity.EventWebhookPing, Data: data, CreatedAt: uc.now()})

	return status, true, err
}

// Run delivers until ctx ends: on every published event, and on a tick for
// the retries. Old events are swept once an hour.
func (uc *UseCase) Run(ctx context.Context) {
	ticker := time.NewTicker(tick)
	defer ticker.Stop()

	var lastPrune time.Time

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-uc.events.Published():
		}

		uc.DeliverPending(ctx)

		if uc.now().Sub(lastPrune) >= pruneEvery {
			lastPrune = uc.now()
			if _, err := uc.events.Prune(ctx); err != nil && ctx.Err() == nil {
				uc.l.Error(fmt.Errorf("webhooks: pruning old events: %w", err))
			}
		}
	}
}

// DeliverPending makes one pass over every enabled webhook that is due.
func (uc *UseCase) DeliverPending(ctx context.Context) {
	uc.deliverMu.Lock()
	defer uc.deliverMu.Unlock()

	hooks, err := uc.repo.List(ctx)
	if err != nil {
		if ctx.Err() == nil {
			uc.l.Error(fmt.Errorf("webhooks: %w", err))
		}

		return
	}

	now := uc.now()

	for i := range hooks {
		hook := &hooks[i]
		if !hook.Enabled || (hook.NextAttemptAt != nil && hook.NextAttemptAt.After(now)) {
			continue
		}

		if err = uc.deliver(ctx, hook); err != nil && ctx.Err() == nil {
			uc.l.Error(fmt.Errorf("webhooks: %q: %w", hook.Name, err))
		}
	}
}

// deliver sends one webhook what is waiting for it, in order, stopping at the
// first failure so nothing is skipped.
func (uc *UseCase) deliver(ctx context.Context, hook *entity.Webhook) error {
	events, err := uc.events.After(ctx, hook.Cursor, hook.EventTypes, batch)
	if err != nil || len(events) == 0 {
		return err
	}

	recovered := false

	for i := range events {
		status, perr := uc.post(ctx, hook, &events[i])
		hook.LastStatus = status

		if perr != nil {
			if ctx.Err() != nil {
				break // shutting down: not the receiver's fault
			}

			uc.fail(hook, perr)

			break
		}

		recovered = recovered || hook.Failures > 0
		at := uc.now()
		hook.Cursor, hook.Failures, hook.NextAttemptAt, hook.LastError, hook.LastDeliveredAt = events[i].ID, 0, nil, "", &at
	}

	if recovered && uc.alerts != nil {
		uc.alerts.Resolve(alertSource, hook.Name)
	}

	return uc.repo.SaveDelivery(context.WithoutCancel(ctx), hook)
}

// fail records a failed attempt and schedules the next one.
func (uc *UseCase) fail(hook *entity.Webhook, err error) {
	hook.Failures++
	hook.LastError = err.Error()
	next := uc.now().Add(Backoff(hook.Failures))
	hook.NextAttemptAt = &next

	if hook.Failures == alertAfter && uc.alerts != nil {
		uc.alerts.Raise(&entity.Alert{
			Source:  alertSource,
			Task:    hook.Name,
			Summary: fmt.Sprintf("Webhook %q has failed %d times in a row; its events are held until it answers", hook.Name, hook.Failures),
			Error:   hook.LastError,
			At:      uc.now(),
		})
	}
}

// Backoff is the wait after the nth failure in a row.
func Backoff(failures int) time.Duration {
	if failures < 1 {
		return 0
	}

	return min(baseBackoff<<min(failures-1, 16), maxBackoff)
}

// envelope is the body of every delivery.
type envelope struct {
	ID        int64            `json:"id"`
	Type      entity.EventType `json:"type"`
	CreatedAt time.Time        `json:"created_at"`
	Data      json.RawMessage  `json:"data"`
}

// post delivers one event and returns the status the receiver answered.
func (uc *UseCase) post(ctx context.Context, hook *entity.Webhook, ev *entity.Event) (int, error) {
	body, err := json.Marshal(envelope{ID: ev.ID, Type: ev.Type, CreatedAt: ev.CreatedAt, Data: ev.Data})
	if err != nil {
		return 0, fmt.Errorf("encoding event %d: %w", ev.ID, err)
	}

	ctx, cancel := context.WithTimeout(ctx, postTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, hook.URL, bytes.NewReader(body))
	if err != nil {
		return 0, fmt.Errorf("building the request: %w", err)
	}

	ts := uc.now().Unix()
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "sendmemes-webhook/1")
	req.Header.Set("X-Sendmemes-Event", string(ev.Type))
	req.Header.Set("X-Sendmemes-Delivery", strconv.FormatInt(ev.ID, 10))
	req.Header.Set("X-Sendmemes-Signature", Sign(hook.Secret, ts, body))

	resp, err := uc.client.Do(req)
	if err != nil {
		return 0, fmt.Errorf("posting event %d: %w", ev.ID, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return resp.StatusCode, fmt.Errorf("%w: event %d got HTTP %d", errRejected, ev.ID, resp.StatusCode)
	}

	return resp.StatusCode, nil
}

// Sign is the X-Sendmemes-Signature of body sent at ts: "t=<ts>,v1=<hex>",
// where v1 is the HMAC-SHA256 of "<ts>.<body>" under the webhook's secret. A
// receiver recomputes it, compares in constant time, and rejects an old ts to
// stop a replay.
func Sign(secret string, ts int64, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(strconv.FormatInt(ts, 10) + "."))
	mac.Write(body)

	return "t=" + strconv.FormatInt(ts, 10) + ",v1=" + hex.EncodeToString(mac.Sum(nil))
}
