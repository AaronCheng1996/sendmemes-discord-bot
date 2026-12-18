package webhooks_test

import (
	"context"
	"crypto/hmac"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/usecase/webhooks"
	"github.com/AaronCheng1996/sendmemes-discord-bot/pkg/logger"
	"github.com/stretchr/testify/require"
)

// memHooks is an in-memory WebhooksRepo.
type memHooks struct {
	mu    sync.Mutex
	hooks map[int64]entity.Webhook
	next  int64
}

func newMemHooks() *memHooks { return &memHooks{hooks: map[int64]entity.Webhook{}} }

func (m *memHooks) List(context.Context) ([]entity.Webhook, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	out := make([]entity.Webhook, 0, len(m.hooks))
	for id := int64(1); id <= m.next; id++ {
		if h, ok := m.hooks[id]; ok {
			out = append(out, h)
		}
	}

	return out, nil
}

func (m *memHooks) Get(_ context.Context, id int64) (entity.Webhook, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	h, ok := m.hooks[id]

	return h, ok, nil
}

func (m *memHooks) Create(_ context.Context, w entity.Webhook) (entity.Webhook, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.next++
	w.ID = m.next
	m.hooks[w.ID] = w

	return w, nil
}

func (m *memHooks) Update(_ context.Context, w entity.Webhook) (entity.Webhook, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.hooks[w.ID] = w

	return w, nil
}

func (m *memHooks) Delete(_ context.Context, id int64) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	_, ok := m.hooks[id]
	delete(m.hooks, id)

	return ok, nil
}

func (m *memHooks) SaveDelivery(_ context.Context, w *entity.Webhook) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.hooks[w.ID] = *w

	return nil
}

func (m *memHooks) get(id int64) entity.Webhook {
	m.mu.Lock()
	defer m.mu.Unlock()

	return m.hooks[id]
}

// memEvents is an in-memory EventSource.
type memEvents struct{ events []entity.Event }

func (m *memEvents) add(typ entity.EventType) {
	m.events = append(m.events, entity.Event{ID: int64(len(m.events) + 1), Type: typ, Data: json.RawMessage(`{"n":` + strconv.Itoa(len(m.events)+1) + `}`)})
}

func (m *memEvents) After(_ context.Context, after int64, types []entity.EventType, limit int) ([]entity.Event, error) {
	var out []entity.Event

	for _, e := range m.events {
		w := entity.Webhook{EventTypes: types}
		if e.ID > after && w.Wants(e.Type) && len(out) < limit {
			out = append(out, e)
		}
	}

	return out, nil
}

func (m *memEvents) LatestID(context.Context) (int64, error) { return int64(len(m.events)), nil }
func (m *memEvents) Published() <-chan struct{}              { return nil }
func (m *memEvents) Prune(context.Context) (int64, error)    { return 0, nil }

// alertLog records raises and resolves.
type alertLog struct {
	mu       sync.Mutex
	raised   []string
	resolved []string
}

func (a *alertLog) Raise(al *entity.Alert) {
	a.mu.Lock()
	defer a.mu.Unlock()

	a.raised = append(a.raised, al.Task)
}

func (a *alertLog) Resolve(_, task string) {
	a.mu.Lock()
	defer a.mu.Unlock()

	a.resolved = append(a.resolved, task)
}

// receiver is a webhook endpoint that checks every signature.
type receiver struct {
	t      *testing.T
	secret string
	mu     sync.Mutex
	got    []int64
	fail   bool
}

func (r *receiver) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	body, err := io.ReadAll(req.Body)
	require.NoError(r.t, err)

	sig := req.Header.Get("X-Sendmemes-Signature")
	ts, err := strconv.ParseInt(strings.TrimPrefix(strings.Split(sig, ",")[0], "t="), 10, 64)
	require.NoError(r.t, err)
	require.True(r.t, hmac.Equal([]byte(sig), []byte(webhooks.Sign(r.secret, ts, body))), "bad signature")

	var env struct {
		ID   int64            `json:"id"`
		Type entity.EventType `json:"type"`
	}
	require.NoError(r.t, json.Unmarshal(body, &env))
	require.Equal(r.t, string(env.Type), req.Header.Get("X-Sendmemes-Event"))

	r.mu.Lock()
	defer r.mu.Unlock()

	if r.fail {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}

	r.got = append(r.got, env.ID)
	w.WriteHeader(http.StatusNoContent)
}

func (r *receiver) setFail(f bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.fail = f
}

func (r *receiver) received() []int64 {
	r.mu.Lock()
	defer r.mu.Unlock()

	return append([]int64(nil), r.got...)
}

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

// A new webhook gets only what happens after it is made, in order, signed,
// filtered to its types; a failing receiver holds its queue with a growing
// backoff, raises an alert on the fifth failure in a row, and gets everything
// it missed once it answers again.
func TestWebhookDelivery(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	events := &memEvents{}
	events.add(entity.EventAlbumCreated) // before the webhook: never sent

	repo := newMemHooks()
	alerts := &alertLog{}
	clk := &clock{t: time.Date(2026, 12, 19, 9, 0, 0, 0, time.UTC)}
	uc := webhooks.New(repo, events, alerts, logger.New("error"), webhooks.WithClock(clk.now))

	rcv := &receiver{t: t}
	srv := httptest.NewServer(rcv)
	t.Cleanup(srv.Close)

	name, url := "phone", srv.URL
	hook, secret, err := uc.Create(ctx, entity.WebhookInput{
		Name: &name, URL: &url, EventTypes: []string{"album.created", "alert.raised"},
	})
	require.NoError(t, err)
	require.True(t, strings.HasPrefix(secret, "whsec_"))
	require.Equal(t, int64(1), hook.Cursor)
	rcv.secret = secret

	events.add(entity.EventAlbumCreated) // 2
	events.add(entity.EventRunFinished)  // 3: not subscribed
	events.add(entity.EventAlertRaised)  // 4

	uc.DeliverPending(ctx)
	require.Equal(t, []int64{2, 4}, rcv.received())
	require.Equal(t, int64(4), repo.get(hook.ID).Cursor)

	// The receiver goes down.
	rcv.setFail(true)
	events.add(entity.EventAlbumCreated) // 5

	for i := 1; i <= 5; i++ {
		uc.DeliverPending(ctx)
		h := repo.get(hook.ID)
		require.Equal(t, i, h.Failures)
		require.Equal(t, http.StatusInternalServerError, h.LastStatus)
		require.Equal(t, clk.t.Add(webhooks.Backoff(i)), *h.NextAttemptAt)

		uc.DeliverPending(ctx) // not due yet: nothing happens
		require.Equal(t, i, repo.get(hook.ID).Failures)

		clk.t = *h.NextAttemptAt
	}

	require.Equal(t, []string{"phone"}, alerts.raised, "one alert, on the fifth failure")

	// Back up: the held event goes out, and the alert is resolved.
	rcv.setFail(false)
	uc.DeliverPending(ctx)
	require.Equal(t, []int64{2, 4, 5}, rcv.received())

	h := repo.get(hook.ID)
	require.Zero(t, h.Failures)
	require.Nil(t, h.NextAttemptAt)
	require.Equal(t, []string{"phone"}, alerts.resolved)
}

// A test ping reaches the receiver and leaves the queue where it was.
func TestWebhookTest(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	repo := newMemHooks()
	uc := webhooks.New(repo, &memEvents{}, nil, logger.New("error"))

	rcv := &receiver{t: t}
	srv := httptest.NewServer(rcv)
	t.Cleanup(srv.Close)

	name, url := "ping", srv.URL
	hook, secret, err := uc.Create(ctx, entity.WebhookInput{Name: &name, URL: &url})
	require.NoError(t, err)
	rcv.secret = secret

	status, found, err := uc.Test(ctx, hook.ID)
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, http.StatusNoContent, status)
	require.Equal(t, []int64{0}, rcv.received())
	require.Equal(t, hook.Cursor, repo.get(hook.ID).Cursor)

	_, found, err = uc.Test(ctx, 99)
	require.NoError(t, err)
	require.False(t, found)
}

// Editing a failing webhook clears its backoff, and a bad edit saves nothing.
func TestWebhookUpdate(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	repo := newMemHooks()
	uc := webhooks.New(repo, &memEvents{}, nil, logger.New("error"))

	name, url := "x", "https://example.invalid/hook"
	hook, secret, err := uc.Create(ctx, entity.WebhookInput{Name: &name, URL: &url})
	require.NoError(t, err)

	failing := repo.get(hook.ID)
	next := time.Now().Add(time.Hour)
	failing.Failures, failing.NextAttemptAt = 3, &next
	require.NoError(t, repo.SaveDelivery(ctx, &failing))

	newURL := "https://example.invalid/fixed"
	saved, rotated, found, err := uc.Update(ctx, hook.ID, entity.WebhookInput{URL: &newURL}, true)
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, newURL, saved.URL)
	require.NotEmpty(t, rotated)
	require.NotEqual(t, secret, rotated)
	require.Zero(t, repo.get(hook.ID).Failures)
	require.Nil(t, repo.get(hook.ID).NextAttemptAt)

	bad := "ftp://nope"
	_, _, found, err = uc.Update(ctx, hook.ID, entity.WebhookInput{URL: &bad}, false)
	require.ErrorIs(t, err, entity.ErrInvalidWebhook)
	require.True(t, found)
	require.Equal(t, newURL, repo.get(hook.ID).URL)
}

func TestBackoff(t *testing.T) {
	t.Parallel()

	require.Equal(t, time.Duration(0), webhooks.Backoff(0))
	require.Equal(t, 30*time.Second, webhooks.Backoff(1))
	require.Equal(t, time.Minute, webhooks.Backoff(2))
	require.Equal(t, time.Hour, webhooks.Backoff(30))
}
