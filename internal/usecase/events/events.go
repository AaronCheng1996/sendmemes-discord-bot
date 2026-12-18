// Package events keeps the event outbox: what happened, in order, for the
// webhook dispatcher and the feeds to read.
package events

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/repo"
	"github.com/AaronCheng1996/sendmemes-discord-bot/pkg/logger"
)

const (
	// Retention is how long an event is kept. A webhook that has been down
	// longer than this misses what fell out; a feed client that was away as
	// long reloads instead.
	Retention = 30 * 24 * time.Hour
	// MaxFeedLimit caps one page of a feed.
	MaxFeedLimit = 500
	// publishTimeout bounds storing one event, which happens on the
	// publisher's path.
	publishTimeout = 5 * time.Second
)

// UseCase is the event outbox.
type UseCase struct {
	repo repo.EventsRepo
	l    logger.Interface
	// published is signaled (without blocking) after every stored event,
	// so the webhook dispatcher can wake at once instead of on its tick.
	published chan struct{}
}

// New creates the events use case.
func New(r repo.EventsRepo, l logger.Interface) *UseCase {
	return &UseCase{repo: r, l: l, published: make(chan struct{}, 1)}
}

// Published is signaled after an event is stored.
func (uc *UseCase) Published() <-chan struct{} { return uc.published }

// Publish stores an event. data is encoded as JSON; nil stores {}.
func (uc *UseCase) Publish(ctx context.Context, typ entity.EventType, data any) {
	raw := []byte("{}")

	if data != nil {
		b, err := json.Marshal(data)
		if err != nil {
			uc.l.Error(fmt.Errorf("events: encoding a %s event: %w", typ, err))
			return
		}

		raw = b
	}

	// The caller's context may be a request that is about to end; the event
	// still has to be stored.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), publishTimeout)
	defer cancel()

	if _, err := uc.repo.Append(ctx, typ, raw); err != nil {
		uc.l.Error(fmt.Errorf("events: storing a %s event: %w", typ, err))
		return
	}

	select {
	case uc.published <- struct{}{}:
	default:
	}
}

// Feed returns the events after an id, and the newest id overall.
func (uc *UseCase) Feed(ctx context.Context, after int64, types []entity.EventType, limit int) ([]entity.Event, int64, error) {
	if limit <= 0 || limit > MaxFeedLimit {
		limit = MaxFeedLimit
	}

	latest, err := uc.repo.LatestID(ctx)
	if err != nil {
		return nil, 0, fmt.Errorf("EventsUseCase - Feed: %w", err)
	}

	if after >= latest {
		return []entity.Event{}, latest, nil
	}

	events, err := uc.repo.After(ctx, after, types, limit)
	if err != nil {
		return nil, 0, fmt.Errorf("EventsUseCase - Feed: %w", err)
	}

	return events, latest, nil
}

// LatestID is the newest event's id.
func (uc *UseCase) LatestID(ctx context.Context) (int64, error) {
	return uc.repo.LatestID(ctx)
}

// After is the dispatcher's read: the events after an id, of some types.
func (uc *UseCase) After(ctx context.Context, after int64, types []entity.EventType, limit int) ([]entity.Event, error) {
	return uc.repo.After(ctx, after, types, limit)
}

// Prune removes the events older than Retention.
func (uc *UseCase) Prune(ctx context.Context) (int64, error) {
	return uc.repo.DeleteBefore(ctx, time.Now().Add(-Retention))
}

// ObserveRun publishes a finished task run, so a webhook can follow every
// send, sync and external run without polling the run log.
func (uc *UseCase) ObserveRun(run *entity.TaskRun) {
	uc.Publish(context.Background(), entity.EventRunFinished, map[string]any{
		"run_id":      run.ID,
		"source":      run.Source,
		"task":        run.Task,
		"status":      run.Status,
		"summary":     run.Summary,
		"error":       run.Error,
		"started_at":  run.StartedAt,
		"finished_at": run.FinishedAt,
	})

	if data, ok := entity.DeliveryEventData(run); ok {
		uc.Publish(context.Background(), entity.EventDeliverySent, data)
	}
}

// Nop publishes nothing: what a use case holds until it is given a real
// publisher, so it never has to check for nil.
type Nop struct{}

// Publish does nothing.
func (Nop) Publish(context.Context, entity.EventType, any) {}
