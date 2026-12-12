package alerts

import (
	"context"
	"errors"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/repo"
	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/usecase"
)

// SourceAuthTask is the task name a media source's credential alert uses, as
// in ("pcloud", "auth").
const SourceAuthTask = "auth"

// WatchSource wraps a media source so a credential rejection raises an alert
// under (name, SourceAuthTask) and the next call that works resolves it. It
// sits on the source rather than on the sync because sends resolve download
// links too, and a revoked token breaks those first.
func WatchSource(src repo.MediaSource, name string, alerts usecase.Alerts) repo.MediaSource {
	return &watchedSource{MediaSource: src, name: name, alerts: alerts}
}

type watchedSource struct {
	repo.MediaSource
	name   string
	alerts usecase.Alerts
}

func (w *watchedSource) observe(err error) {
	switch {
	case err == nil:
		w.alerts.Resolve(w.name, SourceAuthTask)
	case errors.Is(err, repo.ErrSourceAuth):
		w.alerts.Raise(&entity.Alert{
			Source:  w.name,
			Task:    SourceAuthTask,
			Summary: "The media source rejected the bot's credentials. Syncs and sends that need it fail until they are renewed.",
			Error:   err.Error(),
		})
	}
}

func (w *watchedSource) ListMedia(ctx context.Context) ([]repo.MediaEntry, error) {
	out, err := w.MediaSource.ListMedia(ctx)
	w.observe(err)

	return out, err
}

//nolint:gocritic // the signature is repo.MediaSource's
func (w *watchedSource) ResolveDownloadURL(ctx context.Context, m entity.Image) (string, error) {
	out, err := w.MediaSource.ResolveDownloadURL(ctx, m)
	w.observe(err)

	return out, err
}

//nolint:gocritic // the signature is repo.MediaSource's
func (w *watchedSource) ResolveShareURL(ctx context.Context, m entity.Image) (string, error) {
	out, err := w.MediaSource.ResolveShareURL(ctx, m)
	w.observe(err)

	return out, err
}

//nolint:gocritic // the signature is repo.MediaSource's
func (w *watchedSource) OpenMedia(ctx context.Context, m entity.Image, variant entity.MediaVariant, byteRange string) (repo.MediaStream, error) {
	out, err := w.MediaSource.OpenMedia(ctx, m, variant, byteRange)
	w.observe(err)

	return out, err
}
