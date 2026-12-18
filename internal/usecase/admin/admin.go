package admin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/repo"
	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/usecase"
)

// UseCase provides admin CRUD and settings operations.
type UseCase struct {
	albums      repo.AlbumsRepo
	images      repo.ImagesRepo
	imagesUC    usecase.Images
	rules       usecase.Rules
	appSettings usecase.AppSettings
	audit       repo.AdminAuditRepo
	syncEvents  repo.SyncEventsRepo
	taskRuns    usecase.TaskRuns
	system      repo.SystemRepo
	stats       repo.StatsRepo
	runtime     usecase.AdminRuntime
	jobs        usecase.Jobs
	// alerts is optional; without it the overview reports alerts as off.
	alerts usecase.Alerts
	// catalog counts what a catalog rule's backfill would post; nil leaves
	// that count at zero.
	catalog usecase.Catalog
	// files holds albums' sidecar files; nil lists none.
	files repo.AlbumFilesRepo
	// publisher hears about album edits; nil publishes nothing.
	publisher usecase.EventPublisher
	// defaultSendMode is applied when CreateAlbum/UpdateAlbum omit a send mode.
	defaultSendMode entity.AlbumSendMode
	// started is when this process came up, which is also when the bot's
	// schedule timers started: a duration schedule counts from it.
	started time.Time
}

// Option configures the admin use case beyond its required collaborators.
type Option func(*UseCase)

// WithAlerts lets the overview report whether failure alerts are on.
func WithAlerts(a usecase.Alerts) Option { return func(uc *UseCase) { uc.alerts = a } }

// errNoRuntime is returned by a manual trigger when no bot is attached.
var errNoRuntime = errors.New("runtime trigger is not available")

// WithPublisher has album edits published as events, so a viewer can show
// a changed display or a deleted album without waiting for its next reload.
func WithPublisher(p usecase.EventPublisher) Option { return func(uc *UseCase) { uc.publisher = p } }

// publishAlbum publishes an album event, when there is a publisher.
func (uc *UseCase) publishAlbum(ctx context.Context, typ entity.EventType, a *entity.Album) {
	if uc.publisher != nil {
		uc.publisher.Publish(ctx, typ, entity.AlbumEventData{AlbumID: a.ID, AlbumName: a.Name})
	}
}

// WithCatalog lets a catalog rule's preview count the albums its forum has no
// post for yet.
func WithCatalog(c usecase.Catalog) Option { return func(uc *UseCase) { uc.catalog = c } }

// WithAlbumFiles lets the dashboard list albums' sidecar files.
func WithAlbumFiles(f repo.AlbumFilesRepo) Option { return func(uc *UseCase) { uc.files = f } }

// New creates admin usecase.
func New(
	albums repo.AlbumsRepo,
	images repo.ImagesRepo,
	imagesUC usecase.Images,
	rules usecase.Rules,
	appSettings usecase.AppSettings,
	audit repo.AdminAuditRepo,
	syncEvents repo.SyncEventsRepo,
	taskRuns usecase.TaskRuns,
	system repo.SystemRepo,
	stats repo.StatsRepo,
	runtime usecase.AdminRuntime,
	jobs usecase.Jobs,
	defaultSendMode entity.AlbumSendMode,
	opts ...Option,
) *UseCase {
	uc := &UseCase{
		albums:          albums,
		images:          images,
		imagesUC:        imagesUC,
		rules:           rules,
		appSettings:     appSettings,
		audit:           audit,
		syncEvents:      syncEvents,
		taskRuns:        taskRuns,
		system:          system,
		stats:           stats,
		runtime:         runtime,
		jobs:            jobs,
		defaultSendMode: defaultSendMode,
		started:         time.Now(),
	}
	for _, opt := range opts {
		opt(uc)
	}

	return uc
}

// ListAlbums returns paginated albums with preview URLs already resolved.
// Preview rule: cover image (if has_cover && cover_image_id) → first image in album → empty.
// pCloud previews are getpubthumb thumbnails off the persisted public share
// link, so repeat listings cost no upstream API calls once resolved.
func (uc *UseCase) ListAlbums(ctx context.Context, q repo.AlbumAdminListQuery, offset, limit int) ([]entity.Album, int, error) {
	items, err := uc.albums.List(ctx, q, offset, limit)
	if err != nil {
		return nil, 0, err
	}
	total, err := uc.albums.Count(ctx, q)
	if err != nil {
		return nil, 0, err
	}
	for i := range items {
		url, perr := uc.resolveAlbumPreviewURL(ctx, &items[i])
		if perr != nil {
			// Preview is best-effort; skip without failing the whole list.
			continue
		}
		items[i].PreviewURL = url
	}
	return items, total, nil
}

// resolveAlbumPreviewURL picks the album's cover image (if any) or the lowest-id
// image as a fallback, then resolves it to a public URL. An album with no image
// at all yields an empty URL and no error.
func (uc *UseCase) resolveAlbumPreviewURL(ctx context.Context, album *entity.Album) (string, error) {
	var img entity.Image
	if album.HasCover && album.CoverImageID > 0 {
		var err error
		img, err = uc.images.GetByID(ctx, album.CoverImageID)
		if err != nil {
			return "", err
		}
	} else {
		fallback, found, err := uc.images.GetFirstByAlbum(ctx, album.ID)
		if err != nil {
			return "", err
		}
		if !found {
			return "", nil
		}
		img = fallback
	}
	url, err := uc.imagesUC.ResolvePreviewURL(ctx, img)
	if err != nil {
		return "", err
	}

	return url, nil
}

func (uc *UseCase) GetAlbum(ctx context.Context, id int) (entity.Album, error) {
	return uc.albums.GetByID(ctx, id)
}

// normalizeAlbumSendMode validates sendMode, substituting the configured
// default when it is empty (instead of the hardcoded Random from ParseAlbumSendMode).
func (uc *UseCase) normalizeAlbumSendMode(sendMode entity.AlbumSendMode) (entity.AlbumSendMode, error) {
	if strings.TrimSpace(string(sendMode)) == "" {
		return uc.defaultSendMode, nil
	}
	return entity.ParseAlbumSendMode(string(sendMode))
}

// errAlbumNameRequired is returned for an album saved without a name.
var errAlbumNameRequired = errors.New("album name is required")

func normalizeAlbumSendConfigJSON(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return emptyConfigJSON, nil
	}
	var payload any
	if err := json.Unmarshal([]byte(raw), &payload); err != nil {
		return "", fmt.Errorf("send_config_json must be valid JSON: %w", err)
	}
	return raw, nil
}

// normalizeAlbumEdit validates every field of e and returns it ready to store.
func (uc *UseCase) normalizeAlbumEdit(e entity.AlbumEdit) (entity.AlbumEdit, error) {
	out := entity.AlbumEdit{Name: strings.TrimSpace(e.Name)}
	if out.Name == "" {
		return entity.AlbumEdit{}, errAlbumNameRequired
	}

	var err error
	if out.SendMode, err = uc.normalizeAlbumSendMode(e.SendMode); err != nil {
		return entity.AlbumEdit{}, err
	}

	if out.SendConfigJSON, err = normalizeAlbumSendConfigJSON(e.SendConfigJSON); err != nil {
		return entity.AlbumEdit{}, err
	}

	if e.Display != nil {
		d, derr := entity.ParseAlbumDisplay(string(*e.Display))
		if derr != nil {
			return entity.AlbumEdit{}, derr
		}

		out.Display = &d
	}

	if e.Attributes != nil {
		if out.Attributes, err = entity.NormalizeAlbumAttributes(e.Attributes); err != nil {
			return entity.AlbumEdit{}, err
		}
	}

	return out, nil
}

func (uc *UseCase) CreateAlbum(ctx context.Context, e entity.AlbumEdit) (entity.Album, error) {
	e, err := uc.normalizeAlbumEdit(e)
	if err != nil {
		return entity.Album{}, err
	}

	a, err := uc.albums.Create(ctx, e)
	if err == nil {
		uc.publishAlbum(ctx, entity.EventAlbumCreated, &a)
	}

	return a, err
}

func (uc *UseCase) UpdateAlbum(ctx context.Context, id int, e entity.AlbumEdit) (entity.Album, error) {
	e, err := uc.normalizeAlbumEdit(e)
	if err != nil {
		return entity.Album{}, err
	}

	a, err := uc.albums.Update(ctx, id, e)
	if err == nil {
		uc.publishAlbum(ctx, entity.EventAlbumUpdated, &a)
	}

	return a, err
}

func (uc *UseCase) DeleteAlbum(ctx context.Context, id int) error {
	// Read first, best-effort, so the event can name what was deleted.
	a, gerr := uc.albums.GetByID(ctx, id)
	if gerr != nil {
		a = entity.Album{ID: id}
	}

	if err := uc.albums.Delete(ctx, id); err != nil {
		return err
	}

	uc.publishAlbum(ctx, entity.EventAlbumDeleted, &a)

	return nil
}

// ListImages returns paginated images with preview URLs already resolved.
// pCloud URLs go through PCloudClient's in-memory cache to limit upstream API calls.
func (uc *UseCase) ListImages(ctx context.Context, q repo.ImageAdminListQuery, offset, limit int) ([]entity.Image, int, error) {
	items, err := uc.images.List(ctx, q, offset, limit)
	if err != nil {
		return nil, 0, err
	}
	total, err := uc.images.Count(ctx, q)
	if err != nil {
		return nil, 0, err
	}
	for i := range items {
		url, perr := uc.imagesUC.ResolveURL(ctx, items[i])
		if perr != nil {
			continue
		}
		items[i].PreviewURL = url
	}
	return items, total, nil
}

func (uc *UseCase) GetImage(ctx context.Context, id int) (entity.Image, error) {
	return uc.images.GetByID(ctx, id)
}

func (uc *UseCase) CreateImage(ctx context.Context, img entity.Image) (entity.Image, error) {
	if strings.TrimSpace(img.URL) == "" {
		return entity.Image{}, fmt.Errorf("image url is required")
	}
	return uc.images.Insert(ctx, img)
}

func (uc *UseCase) UpdateImage(ctx context.Context, img entity.Image) (entity.Image, error) {
	if img.ID <= 0 {
		return entity.Image{}, fmt.Errorf("image id is required")
	}
	if strings.TrimSpace(img.URL) == "" {
		return entity.Image{}, fmt.Errorf("image url is required")
	}
	return uc.images.Update(ctx, img)
}

func (uc *UseCase) DeleteImage(ctx context.Context, id int) error {
	return uc.images.Delete(ctx, id)
}

// --- Delivery rules -------------------------------------------------------

func (uc *UseCase) ListRules(ctx context.Context) ([]entity.DeliveryRule, error) {
	return uc.rules.List(ctx)
}

func (uc *UseCase) GetRule(ctx context.Context, id int64) (entity.DeliveryRule, error) {
	return uc.rules.Get(ctx, id)
}

func (uc *UseCase) CreateRule(ctx context.Context, rule entity.DeliveryRule, actor string) (entity.DeliveryRule, error) {
	out, err := uc.rules.Create(ctx, rule)
	if err != nil {
		return entity.DeliveryRule{}, err
	}
	_ = uc.RecordAudit(ctx, actor, "rule.create", "delivery_rule", strconv.FormatInt(out.ID, 10), map[string]any{
		"trigger_type": out.TriggerType, "channel_id": out.ChannelID, "name": out.Name,
		"selection": out.Selection,
	})
	return out, nil
}

func (uc *UseCase) UpdateRule(ctx context.Context, id int64, rule entity.DeliveryRule, actor string) (entity.DeliveryRule, error) {
	out, err := uc.rules.Update(ctx, id, rule)
	if err != nil {
		return entity.DeliveryRule{}, err
	}
	_ = uc.RecordAudit(ctx, actor, "rule.update", "delivery_rule", strconv.FormatInt(id, 10), map[string]any{
		"trigger_type": out.TriggerType, "channel_id": out.ChannelID, "enabled": out.Enabled,
		"selection": out.Selection,
	})
	return out, nil
}

func (uc *UseCase) DeleteRule(ctx context.Context, id int64, actor string) error {
	if err := uc.rules.Delete(ctx, id); err != nil {
		return err
	}
	_ = uc.RecordAudit(ctx, actor, "rule.delete", "delivery_rule", strconv.FormatInt(id, 10), nil)
	return nil
}

// --- Sync settings + manual trigger ---------------------------------------

func (uc *UseCase) GetSyncSettings(ctx context.Context) (entity.AppSettings, error) {
	interval, err := uc.appSettings.GetSyncInterval(ctx)
	if err != nil {
		return entity.AppSettings{}, err
	}
	return entity.AppSettings{SyncInterval: interval}, nil
}

func (uc *UseCase) UpdateSyncSettings(ctx context.Context, interval, actor string) (entity.AppSettings, error) {
	out, err := uc.appSettings.SetSyncInterval(ctx, interval)
	if err != nil {
		return entity.AppSettings{}, err
	}
	_ = uc.RecordAudit(ctx, actor, "sync.settings_update", "app_settings", "sync_interval", map[string]any{
		"sync_interval": out.SyncInterval,
	})
	return out, nil
}

// GetOptions returns the runtime options.
func (uc *UseCase) GetOptions(ctx context.Context) (entity.AppOptions, error) {
	s, err := uc.appSettings.Get(ctx)
	if err != nil {
		return entity.AppOptions{}, err
	}

	return s.Options, nil
}

// UpdateOptions applies a JSON merge of option fields and audits the keys it
// was given along with the values it stored.
func (uc *UseCase) UpdateOptions(ctx context.Context, patch json.RawMessage, actor string) (entity.AppOptions, error) {
	out, err := uc.appSettings.SetOptions(ctx, patch)
	if err != nil {
		return entity.AppOptions{}, err
	}

	var keys map[string]json.RawMessage

	changed := []string{}
	if json.Unmarshal(patch, &keys) == nil {
		for k := range keys {
			changed = append(changed, k)
		}
	}

	sort.Strings(changed)
	_ = uc.RecordAudit(ctx, actor, "settings.options_update", "app_settings", "options", map[string]any{
		"changed": changed,
		"options": out,
	})

	return out, nil
}

// TestRule queues a preview of one delivery rule, so operators can see the
// styling a rule produces without waiting for its trigger.
func (uc *UseCase) TestRule(ctx context.Context, ruleID int64, albumID int, actor string) (entity.Job, error) {
	if uc.runtime == nil {
		return entity.Job{}, fmt.Errorf("runtime trigger is not available")
	}
	rule, err := uc.rules.Get(ctx, ruleID)
	if err != nil {
		return entity.Job{}, err
	}

	label := rule.Name
	if label == "" {
		label = fmt.Sprintf("rule #%d", rule.ID)
	}

	return uc.jobs.Start(entity.JobKindSendTest, label, func(jobCtx context.Context) (map[string]any, error) {
		res, rerr := uc.runtime.SendRuleTest(jobCtx, ruleID, albumID)
		if rerr != nil {
			return nil, rerr
		}
		_ = uc.RecordAudit(jobCtx, actor, "rule.test", "delivery_rule", strconv.FormatInt(ruleID, 10), map[string]any{
			"album_id":   res.AlbumID,
			"album_name": res.AlbumName,
			"channel_id": res.ChannelID,
			"message_id": res.MessageID,
		})
		return map[string]any{"album": res.AlbumName, "channel_id": res.ChannelID}, nil
	}), nil
}

// BackfillCatalog queues a pass that posts every album catalog rule ruleID's
// forum has no post for yet. The rule is checked here, so a wrong one is a
// 400 at once rather than a job that fails a moment later.
func (uc *UseCase) BackfillCatalog(ctx context.Context, ruleID int64, actor string) (entity.Job, error) {
	if uc.runtime == nil {
		return entity.Job{}, errNoRuntime
	}

	rule, err := uc.rules.Get(ctx, ruleID)
	if err != nil {
		return entity.Job{}, err
	}

	if rule.TriggerType != entity.TriggerCatalog {
		return entity.Job{}, fmt.Errorf("rule %d is a %s rule: %w", ruleID, rule.TriggerType, entity.ErrNotCatalogRule)
	}

	label := rule.Name
	if label == "" {
		label = fmt.Sprintf("rule #%d", rule.ID)
	}

	return uc.jobs.Start(entity.JobKindCatalogBackfill, label, func(jobCtx context.Context) (map[string]any, error) {
		res, rerr := uc.runtime.BackfillCatalog(jobCtx, ruleID)
		result := map[string]any{
			"pending": res.Pending,
			"posted":  res.Posted,
			"failed":  res.Failed,
		}

		if res.Stopped != "" {
			result["stopped"] = res.Stopped
		}

		_ = uc.RecordAudit(jobCtx, actor, "rule.catalog_backfill", "delivery_rule", strconv.FormatInt(ruleID, 10), result)

		if rerr != nil {
			return nil, rerr
		}

		return result, nil
	}), nil
}

// UpdateMessageDefaults stores the app-wide message presentation defaults.
func (uc *UseCase) UpdateMessageDefaults(ctx context.Context, style entity.MessageStyle, actor string) (entity.AppSettings, error) {
	out, err := uc.appSettings.SetMessageDefaults(ctx, style)
	if err != nil {
		return entity.AppSettings{}, err
	}
	_ = uc.RecordAudit(ctx, actor, "settings.message_defaults", "app_settings", "message_defaults", map[string]any{
		"use_embed": style.UseEmbed,
		"title":     style.Title,
		"body":      style.Body,
	})
	return out, nil
}

func (uc *UseCase) TriggerSyncNow(ctx context.Context, actor string) (entity.Job, error) {
	if uc.runtime == nil {
		return entity.Job{}, fmt.Errorf("runtime trigger is not available")
	}
	job := uc.jobs.Start(entity.JobKindSync, "pCloud sync", func(jctx context.Context) (map[string]any, error) {
		report, err := uc.runtime.TriggerSyncNow(jctx)
		if err != nil {
			return nil, err
		}
		result := map[string]any{
			"events":         len(report.Events),
			"initial_import": report.InitialImport,
		}
		_ = uc.RecordAudit(jctx, actor, "sync.trigger_now", "sync", "", result)
		return result, nil
	})
	return job, nil
}

// ListJobs returns the most recent background jobs, newest first.
func (uc *UseCase) ListJobs(_ context.Context) []entity.Job {
	if uc.jobs == nil {
		return nil
	}
	return uc.jobs.List()
}

func (uc *UseCase) RecordAudit(ctx context.Context, actor, action, targetType, targetID string, metadata map[string]any) error {
	if uc.audit == nil {
		return nil
	}
	if actor == "" {
		actor = "api_key"
	}
	return uc.audit.Insert(ctx, entity.AdminAuditLog{
		Actor:      actor,
		Action:     action,
		TargetType: targetType,
		TargetID:   targetID,
		Metadata:   metadata,
	})
}

// ListSyncEvents returns paginated sync discovery events, newest first.
func (uc *UseCase) ListSyncEvents(ctx context.Context, offset, limit int) ([]entity.SyncEvent, int, error) {
	items, err := uc.syncEvents.List(ctx, offset, limit)
	if err != nil {
		return nil, 0, err
	}
	total, err := uc.syncEvents.Count(ctx)
	if err != nil {
		return nil, 0, err
	}
	return items, total, nil
}

// ListSyncEventMedia resolves an activity event's sampled file names to image
// rows with preview URLs.
//
// The event stores at most a handful of names, which is the cap on what this can
// return — and comfortably more than the dashboard shows. Matching on names
// rather than "the album's newest files" is what keeps an old event showing what
// *it* was about rather than whatever arrived since.
func (uc *UseCase) ListSyncEventMedia(ctx context.Context, eventID int64) ([]entity.Image, error) {
	ev, err := uc.syncEvents.GetByID(ctx, eventID)
	if err != nil {
		return nil, err
	}
	if ev.AlbumID == 0 || len(ev.FileNames) == 0 {
		return nil, nil
	}

	items, err := uc.images.ListByAlbumAndNames(ctx, ev.AlbumID, ev.FileNames)
	if err != nil {
		return nil, err
	}
	uc.attachPreviewURLs(ctx, items)

	return items, nil
}

// ListAlbumFiles returns an album's live sidecar files, content included.
func (uc *UseCase) ListAlbumFiles(ctx context.Context, albumID int) ([]entity.AlbumFile, error) {
	if _, err := uc.albums.GetByID(ctx, albumID); err != nil {
		return nil, err
	}

	if uc.files == nil {
		return []entity.AlbumFile{}, nil
	}

	files, err := uc.files.ListByAlbum(ctx, albumID, false)
	if err != nil {
		return nil, fmt.Errorf("AdminUseCase - ListAlbumFiles: %w", err)
	}

	return files, nil
}

// ListAlbumMedia returns the album's first `limit` live files for the dashboard's
// expanded row, cover first. The cover is hoisted here rather than in the
// browser because the server is what knows which image it is.
func (uc *UseCase) ListAlbumMedia(ctx context.Context, albumID, limit int) ([]entity.Image, error) {
	if limit <= 0 {
		limit = 6
	}
	album, err := uc.albums.GetByID(ctx, albumID)
	if err != nil {
		return nil, err
	}

	items, err := uc.images.List(ctx, repo.ImageAdminListQuery{
		AlbumScopeID: albumID,
		SortBy:       "id",
		SortAsc:      true,
	}, 0, limit)
	if err != nil {
		return nil, err
	}
	if album.HasCover && album.CoverImageID > 0 {
		hoistCover(items, album.CoverImageID)
	}
	uc.attachPreviewURLs(ctx, items)

	return items, nil
}

// hoistCover moves the cover to the front of items, in place.
func hoistCover(items []entity.Image, coverID int) {
	for i := range items {
		if items[i].ID != coverID {
			continue
		}
		cover := items[i]
		copy(items[1:i+1], items[:i])
		items[0] = cover

		return
	}
}

// attachPreviewURLs fills in PreviewURL for a set of images.
//
// It resolves *preview* URLs, not download ones: a pCloud download link is
// minted for the server and is both short-lived and IP-bound, so a browser on
// any other address gets nothing. The preview link is the permanent public
// thumbnail — the same one the album cover has always used.
//
// Best-effort per image: one that cannot be resolved still belongs in the
// response, where the caller renders its filename instead.
func (uc *UseCase) attachPreviewURLs(ctx context.Context, items []entity.Image) {
	for i := range items {
		url, err := uc.imagesUC.ResolvePreviewURL(ctx, items[i])
		if err != nil {
			continue
		}
		items[i].PreviewURL = url
	}
}

// ListTaskRuns returns a page of the durable run log plus its total.
func (uc *UseCase) ListTaskRuns(ctx context.Context, q repo.TaskRunListQuery, offset, limit int) ([]entity.TaskRun, int, error) {
	return uc.taskRuns.List(ctx, q, offset, limit)
}

// ListTaskRunSources returns the distinct sources that have reported runs.
func (uc *UseCase) ListTaskRunSources(ctx context.Context) ([]string, error) {
	return uc.taskRuns.Sources(ctx)
}

// HasIngestAPIKey reports whether the run-reporting endpoint has a credential
// in force. Deliberately a boolean: an admin may replace the key, not read it.
func (uc *UseCase) HasIngestAPIKey(ctx context.Context) (bool, error) {
	return uc.appSettings.HasIngestAPIKey(ctx)
}

// SetIngestAPIKey replaces the run-reporting credential and returns whether one
// is now in force. The audit entry records that it changed, never the value.
func (uc *UseCase) SetIngestAPIKey(ctx context.Context, key, actor string) (bool, error) {
	if err := uc.appSettings.SetIngestAPIKey(ctx, key); err != nil {
		return false, err
	}
	configured, err := uc.appSettings.HasIngestAPIKey(ctx)
	if err != nil {
		return false, err
	}
	_ = uc.RecordAudit(ctx, actor, "settings.ingest_key", "settings", "ingest_api_key", map[string]any{
		"configured": configured,
	})

	return configured, nil
}

func (uc *UseCase) GetSystemStatus(ctx context.Context) (entity.SystemStatus, error) {
	interval, err := uc.appSettings.GetSyncInterval(ctx)
	if err != nil {
		return entity.SystemStatus{}, err
	}
	ruleCount, err := uc.rules.Count(ctx)
	if err != nil {
		return entity.SystemStatus{}, err
	}

	dbStatus := uc.databaseStatus(ctx)
	connected, user := uc.discordStatus(ctx)

	nextRun, err := uc.nextScheduledRun(ctx)
	if err != nil {
		return entity.SystemStatus{}, err
	}
	lastSync, err := uc.syncEvents.LatestAt(ctx)
	if err != nil {
		return entity.SystemStatus{}, err
	}
	albumCount, err := uc.albums.Count(ctx, repo.AlbumAdminListQuery{})
	if err != nil {
		return entity.SystemStatus{}, err
	}
	imageCount, err := uc.images.CountByKind(ctx, entity.MediaKindImage)
	if err != nil {
		return entity.SystemStatus{}, err
	}
	videoCount, err := uc.images.CountByKind(ctx, entity.MediaKindVideo)
	if err != nil {
		return entity.SystemStatus{}, err
	}

	return entity.SystemStatus{
		ServerTime:       time.Now().UTC(),
		DatabaseStatus:   dbStatus,
		DiscordConnected: connected,
		DiscordUser:      user,
		SyncInterval:     interval,
		RuleCount:        ruleCount,
		NextScheduledRun: nextRun,
		LastSyncAt:       lastSync,
		AlbumCount:       albumCount,
		ImageCount:       imageCount,
		VideoCount:       videoCount,
	}, nil
}

// databaseStatus pings the database: "ok" or "fail".
func (uc *UseCase) databaseStatus(ctx context.Context) string {
	if uc.system != nil {
		if err := uc.system.Ping(ctx); err != nil {
			return "fail"
		}
	}

	return "ok"
}

// discordStatus reports whether the bot's Discord session is up, and as whom.
func (uc *UseCase) discordStatus(ctx context.Context) (connected bool, user string) {
	if uc.runtime == nil {
		return false, ""
	}

	return uc.runtime.GetDiscordStatus(ctx)
}

// nextScheduledRun returns the earliest NextRunAt among enabled scheduled
// rules, or nil when there are none.
func (uc *UseCase) nextScheduledRun(ctx context.Context) (*time.Time, error) {
	scheduled, err := uc.rules.ListActiveByTrigger(ctx, entity.TriggerScheduled)
	if err != nil {
		return nil, err
	}
	var earliest *time.Time
	for _, rule := range scheduled {
		if rule.NextRunAt == nil {
			continue
		}
		if earliest == nil || rule.NextRunAt.Before(*earliest) {
			earliest = rule.NextRunAt
		}
	}
	return earliest, nil
}

// resolveTargetChannel returns channelID when non-empty, otherwise the first
// enabled scheduled rule's channel and history size.
func (uc *UseCase) resolveTargetChannel(ctx context.Context, channelID string) (string, int, error) {
	channelID = strings.TrimSpace(channelID)
	if channelID != "" {
		return channelID, 0, nil
	}
	ch, history, found, err := uc.rules.FirstScheduledChannel(ctx)
	if err != nil {
		return "", 0, err
	}
	if !found {
		return "", 0, fmt.Errorf("no channel specified and no enabled scheduled rule to fall back to")
	}
	return ch, history, nil
}

func (uc *UseCase) TriggerScheduleNow(ctx context.Context, channelID, actor string) (entity.Job, error) {
	if uc.runtime == nil {
		return entity.Job{}, fmt.Errorf("runtime trigger is not available")
	}
	ch, history, err := uc.resolveTargetChannel(ctx, channelID)
	if err != nil {
		return entity.Job{}, err
	}
	job := uc.jobs.Start(entity.JobKindScheduleSend, ch, func(jctx context.Context) (map[string]any, error) {
		res, err := uc.runtime.TriggerScheduleNow(jctx, ch, history)
		if err != nil {
			return nil, err
		}
		result := map[string]any{
			"triggered":  res.Triggered,
			"album_id":   res.AlbumID,
			"album_name": res.AlbumName,
			"channel_id": res.ChannelID,
			"message_id": res.MessageID,
		}
		_ = uc.RecordAudit(jctx, actor, "schedule.trigger_now", "schedule", ch, result)
		return result, nil
	})
	return job, nil
}

func (uc *UseCase) SendAlbumTest(ctx context.Context, albumID int, channelID, actor string) (entity.Job, error) {
	if uc.runtime == nil {
		return entity.Job{}, fmt.Errorf("runtime trigger is not available")
	}
	ch, _, err := uc.resolveTargetChannel(ctx, channelID)
	if err != nil {
		return entity.Job{}, err
	}
	// Resolve the album name up front for a friendlier job label; fall back to
	// the id when the album cannot be loaded (the job itself will surface the error).
	label := strconv.Itoa(albumID)
	if album, aerr := uc.albums.GetByID(ctx, albumID); aerr == nil && strings.TrimSpace(album.Name) != "" {
		label = album.Name
	}
	job := uc.jobs.Start(entity.JobKindSendTest, label, func(jctx context.Context) (map[string]any, error) {
		res, err := uc.runtime.SendAlbumTest(jctx, ch, albumID)
		if err != nil {
			return nil, err
		}
		result := map[string]any{
			"channel_id": res.ChannelID,
			"album_id":   res.AlbumID,
			"album_name": res.AlbumName,
			"message_id": res.MessageID,
		}
		_ = uc.RecordAudit(jctx, actor, "album.send_test", "album", strconv.Itoa(albumID), result)
		return result, nil
	})
	return job, nil
}
