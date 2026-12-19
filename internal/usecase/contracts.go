// Package usecase implements application business logic. Each logic group in own file.
package usecase

import (
	"context"
	"encoding/json"
	"time"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/repo"
)

//go:generate mockgen -source=contracts.go -destination=./mocks_usecase_test.go -package=usecase_test

type (
	// Images serves album media. Everything that lists an album's contents
	// (GetAlbumBatch, GetRandomFromAlbum, GetComicPages, GetFullAlbum, ...)
	// includes videos alongside images: Discord plays an uploaded video inline,
	// so outside Video mode a clip is just another attachment. Only
	// GetRandomVideo restricts itself to videos, because Video mode wants those
	// specifically.
	Images interface {
		// GetImage returns the default (fallback) image.
		GetImage(ctx context.Context) (entity.Image, error)
		// GetRandom returns one random image from all images.
		GetRandom(ctx context.Context) (entity.Image, error)
		// GetAlbumImages returns up to limit images from the named album.
		// If the album has a cover, it is always the first element; the rest are random.
		GetAlbumImages(ctx context.Context, albumName string, limit int) ([]entity.Image, error)
		// GetRandomAlbumImages picks a random album then returns up to limit images from it.
		// If the album has a cover, it is always the first element; the rest are random.
		GetRandomAlbumImages(ctx context.Context, limit int) ([]entity.Image, error)
		// GetScheduledAlbum draws an album in filter's scope, avoiding the
		// excludeN most recently sent albums and weighing the rest by selection.
		// When all albums fall within the history window it resets and draws
		// from the whole scope. mode is the rule's send-mode override: Video
		// narrows the scope to albums that hold a video, and "" or any other
		// mode leaves it alone. Call MarkAlbumSent after a successful send.
		GetScheduledAlbum(ctx context.Context, excludeN int, filter entity.AlbumPathFilter, selection entity.AlbumSelection, mode entity.AlbumSendMode) (entity.Album, error)
		// PlanScheduledDraw is GetScheduledAlbum without the dice: the albums in
		// scope, the history window, and every album's chance of being picked.
		PlanScheduledDraw(ctx context.Context, excludeN int, filter entity.AlbumPathFilter, selection entity.AlbumSelection, mode entity.AlbumSendMode) (entity.DrawPlan, error)
		// GetAlbumByID returns the album with the given id.
		GetAlbumByID(ctx context.Context, id int) (entity.Album, error)
		// GetAlbumBatch returns up to limit images for album using cover-first rules:
		// cover first (when present), then random non-cover images.
		GetAlbumBatch(ctx context.Context, album entity.Album, limit int) ([]entity.Image, error)
		// GetRandomFromAlbum returns up to limit purely random images from albumID,
		// with no cover pinning (unlike GetAlbumBatch). Used by Single mode, which
		// wants a random pick each time rather than always the cover.
		GetRandomFromAlbum(ctx context.Context, albumID, limit int) ([]entity.Image, error)
		// GetComicPages returns the album's images in reading order: cover first (when
		// present), then remaining images sorted by natural filename order.
		GetComicPages(ctx context.Context, album entity.Album) ([]entity.Image, error)
		// GetRandomVideo returns one random video from the album.
		// Returns (image, true, nil) when a video exists, (zero, false, nil) when none.
		GetRandomVideo(ctx context.Context, albumID int) (entity.Image, bool, error)
		// SetAlbumMode updates the named album's send mode (preserving name and
		// send-config JSON) and returns the updated album.
		SetAlbumMode(ctx context.Context, albumName string, mode entity.AlbumSendMode) (entity.Album, error)
		// MarkAlbumSent stamps last_sent_at = NOW() for albumID so future scheduled sends
		// avoid it for the next excludeN rounds.
		MarkAlbumSent(ctx context.Context, albumID int) error
		// IncrAlbumRating increments positive_rating by 1 for albumID.
		// Called when a user adds any reaction to a scheduled-send message.
		IncrAlbumRating(ctx context.Context, albumID int) error
		// GetFullAlbum returns all non-cover images in the named album ordered by id.
		// The cover (if any) is sent separately by the caller via GetAlbumCover.
		GetFullAlbum(ctx context.Context, albumName string) ([]entity.Image, error)
		// GetAlbumCover returns the cover image for the named album.
		// Returns (image, true, nil) when a cover exists, (zero, false, nil) when it does not.
		GetAlbumCover(ctx context.Context, albumName string) (entity.Image, bool, error)
		// ResolveURL returns a public URL suitable for a Discord embed.
		// For pCloud images it calls GetFileLink; for local paths it prepends HTTP_PUBLIC_URL.
		ResolveURL(ctx context.Context, img entity.Image) (string, error)
		// ResolvePublicURL returns a permanent pCloud public share URL for img,
		// persisting it on first resolution. Unlike ResolveURL the link never
		// expires and is not IP-bound. Non-pCloud images fall back to ResolveURL.
		ResolvePublicURL(ctx context.Context, img entity.Image) (string, error)
		// ResolvePreviewURL returns a URL a browser can render directly in an
		// <img> tag. pCloud images resolve to a getpubthumb thumbnail derived
		// from the persisted public share link; everything else falls back to
		// ResolveURL.
		ResolvePreviewURL(ctx context.Context, img entity.Image) (string, error)
		// TopRated returns up to limit albums ordered by positive_rating DESC.
		TopRated(ctx context.Context, limit int) ([]entity.Album, error)
		// CountAlbumMedia returns how many images and videos the album holds.
		// Used by the {album_images}/{album_videos}/{album_total} caption
		// placeholders, which describe the album rather than the message.
		CountAlbumMedia(ctx context.Context, albumID int) (images, videos int, err error)
	}

	Sync interface {
		// SyncImages fetches the pCloud folder tree and reconciles it with the
		// database, returning a report of newly discovered albums and files.
		SyncImages(ctx context.Context) (entity.SyncReport, error)
	}

	// Rules manages configurable Discord delivery rules.
	Rules interface {
		List(ctx context.Context) ([]entity.DeliveryRule, error)
		// ListActiveByTrigger returns enabled rules of the given trigger type.
		ListActiveByTrigger(ctx context.Context, triggerType string) ([]entity.DeliveryRule, error)
		Get(ctx context.Context, id int64) (entity.DeliveryRule, error)
		Create(ctx context.Context, rule entity.DeliveryRule) (entity.DeliveryRule, error)
		Update(ctx context.Context, id int64, rule entity.DeliveryRule) (entity.DeliveryRule, error)
		Delete(ctx context.Context, id int64) error
		Count(ctx context.Context) (int, error)
		// FirstScheduledChannel returns the channel and history size of the first
		// enabled scheduled rule, used as a default target for manual triggers.
		FirstScheduledChannel(ctx context.Context) (channelID string, historySize int, found bool, err error)
	}

	// Catalog tracks the forum posts album catalog rules keep, one per album
	// per forum. Opening and editing the posts is the bot's job; this only
	// remembers them.
	Catalog interface {
		// Post returns the post channelID keeps for albumID; found is false
		// when it has none.
		Post(ctx context.Context, channelID string, albumID int) (post entity.CatalogPost, found bool, err error)
		// PostByThread returns the post whose thread (and starter message) is
		// threadID.
		PostByThread(ctx context.Context, threadID string) (post entity.CatalogPost, found bool, err error)
		// PostsForAlbum returns every post any forum keeps for albumID.
		PostsForAlbum(ctx context.Context, albumID int) ([]entity.CatalogPost, error)
		// Remember records an opened post, replacing whatever its forum kept
		// for the album.
		Remember(ctx context.Context, post *entity.CatalogPost) error
		// Forget drops the post channelID keeps for albumID, so the next pass
		// opens a fresh one.
		Forget(ctx context.Context, channelID string, albumID int) error
		// Unposted returns the albums in filter's scope with files that
		// channelID has no post for, oldest first.
		Unposted(ctx context.Context, channelID string, filter entity.AlbumPathFilter) ([]entity.Album, error)
	}

	// EventPublisher records that something happened, for webhooks and feeds.
	// Publishing never fails the caller: an event that cannot be stored is
	// logged and dropped, because the thing it reports has already happened.
	EventPublisher interface {
		Publish(ctx context.Context, typ entity.EventType, data any)
	}

	// Events is the event outbox: published to by the use cases, read by
	// the webhook dispatcher and the feeds.
	Events interface {
		EventPublisher
		// Feed returns up to limit events after the id after, oldest first,
		// of the given types (every type when types is empty), and the
		// newest event id overall, which a client that got nothing should
		// remember instead.
		Feed(ctx context.Context, after int64, types []entity.EventType, limit int) (events []entity.Event, latest int64, err error)
	}

	// Webhooks manages the outside URLs events are posted to.
	Webhooks interface {
		List(ctx context.Context) ([]entity.Webhook, error)
		// Create makes a webhook and returns its signing secret, which is
		// shown this once.
		Create(ctx context.Context, in entity.WebhookInput) (hook entity.Webhook, secret string, err error)
		// Update changes a webhook; with rotateSecret it also gets a new
		// secret, returned the once. found is false for an unknown id.
		Update(ctx context.Context, id int64, in entity.WebhookInput, rotateSecret bool) (hook entity.Webhook, secret string, found bool, err error)
		Delete(ctx context.Context, id int64) (bool, error)
		// Test posts a webhook.ping to one webhook now, outside the queue,
		// and reports the status it answered with.
		Test(ctx context.Context, id int64) (status int, found bool, err error)
	}

	// CustomCommands manages the Discord commands added from the dashboard,
	// and runs them for the bot.
	CustomCommands interface {
		List(ctx context.Context) ([]entity.CustomCommand, error)
		// Create makes a command and returns its signing secret, which is
		// shown this once.
		Create(ctx context.Context, in entity.CustomCommandInput) (cmd entity.CustomCommand, secret string, err error)
		// Update changes a command; with rotateSecret it also gets a new
		// secret, returned the once. found is false for an unknown id.
		Update(ctx context.Context, id int64, in entity.CustomCommandInput, rotateSecret bool) (cmd entity.CustomCommand, secret string, found bool, err error)
		Delete(ctx context.Context, id int64) (bool, error)
		// Test calls a command now, as the dashboard, and returns its answer.
		Test(ctx context.Context, id int64) (reply entity.CommandReply, found bool, err error)
		// Enabled returns the commands to register with Discord, by name.
		Enabled(ctx context.Context) ([]entity.CustomCommand, error)
		// Find returns the enabled command called name.
		Find(ctx context.Context, name string) (entity.CustomCommand, bool, error)
		// Invoke runs a command: it posts call to the command's URL and
		// returns what to post back.
		Invoke(ctx context.Context, cmd *entity.CustomCommand, call *entity.CommandCall) (entity.CommandReply, error)
	}

	// APIKeys manages the per-client API keys and checks presented ones.
	APIKeys interface {
		// Create makes a key and returns it with its secret, which is shown
		// this once and never stored.
		Create(ctx context.Context, name string, scopes []string, actor string) (key entity.APIKey, secret string, err error)
		List(ctx context.Context) ([]entity.APIKey, error)
		// Revoke disables a key at once; found is false for an unknown id.
		Revoke(ctx context.Context, id int64) (found bool, err error)
		// Authenticate returns the live key a secret belongs to; found is
		// false for an unknown or revoked secret.
		Authenticate(ctx context.Context, secret string) (key entity.APIKey, found bool, err error)
	}

	// Ratings turns reactions on the bot's posts into album ratings.
	Ratings interface {
		// Track records that messageID shows albumID, so a reaction on it
		// rates that album.
		Track(ctx context.Context, messageID string, albumID int) error
		// React rates the album r's message shows, when it shows one and r's
		// emoji counts (AppOptions.RatingEmojis). albumID is 0 when the
		// message shows no album.
		React(ctx context.Context, r entity.Reaction) (albumID int, counted bool, err error)
	}

	// Digests builds the recap a digest rule posts.
	Digests interface {
		// Summarize reports what rule's scope gained in the period ending now.
		// firedAt is the schedule tick being served (now, for a preview); the
		// period starts at the rule's previous fire when this process has seen
		// one, otherwise at the schedule's previous tick before firedAt.
		Summarize(ctx context.Context, rule *entity.DeliveryRule, firedAt time.Time) (entity.DigestSummary, error)
		// MarkFired records that rule's digest went out covering up to until,
		// so the next one starts there. Previews must not call it.
		MarkFired(ruleID int64, until time.Time)
	}

	// Alerts reports the bot's own failures to an operator channel: failed
	// task runs (its own and those reported through /v1/runs), an empty sync
	// scan, and rejected media-source credentials. Each (source, task) pair
	// alerts at most once per throttle window and posts a recovery when it
	// next succeeds.
	Alerts interface {
		// Settings reports the alert configuration with the env fallback
		// resolved.
		Settings(ctx context.Context) (entity.AlertSettings, error)
		// UpdateSettings stores what is given; a nil argument keeps the
		// current value, and an empty channel falls back to the env var.
		UpdateSettings(ctx context.Context, enabled *bool, channelID *string) (entity.AlertSettings, error)
		// SendTest posts a test alert now, even while alerts are disabled,
		// and returns the channel it went to.
		SendTest(ctx context.Context) (string, error)
		// ObserveRun raises or resolves the run's (source, task) by its
		// status. It never blocks on Discord.
		ObserveRun(run *entity.TaskRun)
		// Raise reports a failure that is not a task run, such as an empty
		// sync scan. It never blocks on Discord.
		Raise(a *entity.Alert)
		// Resolve marks (source, task) as working again, posting a recovery
		// if a failure alert went out for it.
		Resolve(source, task string)
	}

	// AlertPoster delivers one alert to a Discord channel. The bot implements
	// it; the Alerts use case decides what to send and when.
	AlertPoster interface {
		PostAlert(ctx context.Context, channelID string, a *entity.Alert) error
	}

	// AppSettings exposes global runtime settings.
	AppSettings interface {
		// GetSyncInterval returns the effective sync cadence (stored value or env default).
		GetSyncInterval(ctx context.Context) (string, error)
		SetSyncInterval(ctx context.Context, interval string) (entity.AppSettings, error)
		// Get returns the full settings row, including the app-wide message
		// defaults that delivery rules and albums layer on top of.
		Get(ctx context.Context) (entity.AppSettings, error)
		SetMessageDefaults(ctx context.Context, style entity.MessageStyle) (entity.AppSettings, error)
		// GetIngestAPIKey returns the credential guarding POST /v1/runs (stored
		// value, or the env default while none is stored). Server-side only —
		// nothing built on this may put the key in an API response.
		GetIngestAPIKey(ctx context.Context) (string, error)
		// SetIngestAPIKey stores a new ingest credential; empty clears it back
		// to the env default.
		SetIngestAPIKey(ctx context.Context, key string) error
		// SetAlerts stores the alert switch and channel. A nil enabled keeps
		// the stored switch; an empty channel clears the stored one.
		SetAlerts(ctx context.Context, enabled *bool, channelID string) (entity.AppSettings, error)
		// HasIngestAPIKey reports whether any key is in force. This, not the key,
		// is what the dashboard is told.
		HasIngestAPIKey(ctx context.Context) (bool, error)
		// SetOptions applies a JSON merge of AppOptions fields to the stored
		// options. A key that is not an option is entity.ErrInvalidAppOptions.
		SetOptions(ctx context.Context, patch json.RawMessage) (entity.AppOptions, error)
	}

	// Jobs runs long-running deliveries in the background and exposes their state.
	Jobs interface {
		// Start records a running job, runs fn in a goroutine, and returns the job
		// immediately. fn's result/error becomes the job's terminal state.
		Start(kind entity.JobKind, label string, fn func(context.Context) (map[string]any, error)) entity.Job
		// List returns the most recent jobs, newest first.
		List() []entity.Job
	}

	AdminRuntime interface {
		// TriggerScheduleNow sends a random album immediately to channelID.
		TriggerScheduleNow(ctx context.Context, channelID string, historySize int) (entity.ManualScheduleTriggerResult, error)
		// SendAlbumTest posts a preview of albumID to channelID.
		// It does not update last_sent_at or anti-repeat history.
		SendAlbumTest(ctx context.Context, channelID string, albumID int) (entity.ManualScheduleTriggerResult, error)
		// SendRuleTest previews one album styled by ruleID, into that rule's
		// channel. albumID 0 picks a random album.
		SendRuleTest(ctx context.Context, ruleID int64, albumID int) (entity.ManualScheduleTriggerResult, error)
		// TriggerSyncNow runs a pCloud sync immediately and posts notifications.
		TriggerSyncNow(ctx context.Context) (entity.SyncReport, error)
		// BackfillCatalog posts every album in catalog rule ruleID's scope
		// that its forum has no post for yet, oldest first. Wraps
		// entity.ErrNotCatalogRule for a rule of another trigger type.
		BackfillCatalog(ctx context.Context, ruleID int64) (entity.CatalogBackfillResult, error)
		GetDiscordStatus(ctx context.Context) (connected bool, user string)
	}

	// ImageText makes pictures searchable by the words in them. The OCR
	// sidecar feeds it over the ingest API (Pending, OpenMedia, Save); the
	// dashboard and the viewer read it.
	ImageText interface {
		// Pending returns the next pictures to read and how many wait in all.
		Pending(ctx context.Context, limit int) ([]entity.PendingImageText, int, error)
		// OpenMedia streams a picture's original for the reader.
		OpenMedia(ctx context.Context, imageID int) (repo.MediaStream, error)
		// Save stores the reader's result; saved is false for a picture a
		// person corrected, which is never overwritten.
		Save(ctx context.Context, imageID int, t *entity.ImageText) (saved bool, err error)
		// Status reports how far the reader has got, with its latest run.
		Status(ctx context.Context) (entity.ImageTextStatus, error)
		// Reset has the reader go over the failed pictures again, or every
		// picture nobody corrected.
		Reset(ctx context.Context, actor string, failedOnly bool) (int64, error)
		// ResetImages has the reader go over the given pictures again. Text a
		// person corrected is kept.
		ResetImages(ctx context.Context, actor string, imageIDs []int) (int64, error)
		// Get returns one picture's text.
		Get(ctx context.Context, imageID int) (entity.ImageText, error)
		// Correct replaces a picture's text with what a person typed.
		Correct(ctx context.Context, actor string, imageID int, text string) (entity.ImageText, error)
		// Search finds pictures in albums whose text contains query.
		Search(ctx context.Context, query string, offset, limit int) ([]entity.ImageTextHit, int, error)
	}

	// Annotations hands files to annotation workers and keeps what they find.
	Annotations interface {
		// Pending returns the next files for a worker of kind, of media
		// "image" (the default), "video" or "all", and how many wait in all.
		Pending(ctx context.Context, kind, media string, limit int) ([]entity.PendingAnnotation, int, error)
		// OpenMedia streams a file's original for a worker.
		OpenMedia(ctx context.Context, imageID int) (repo.MediaStream, error)
		// Save stores a worker's result for one file.
		Save(ctx context.Context, imageID int, a *entity.Annotation) error
		// Kinds reports how far each kind has got.
		Kinds(ctx context.Context) ([]entity.AnnotationKindStatus, error)
		// ForImage returns every annotation of one file.
		ForImage(ctx context.Context, imageID int) ([]entity.Annotation, error)
		// ForAlbum returns the done annotations of kind on an album's files;
		// every kind when kind is empty.
		ForAlbum(ctx context.Context, albumID int, kind string) ([]entity.Annotation, error)
		// Reset has the workers of kind go over its failed files again, or
		// every file.
		Reset(ctx context.Context, actor, kind string, failedOnly bool) (int64, error)
	}

	// TaskRuns records and reads the durable run log. Writes come from this
	// process (scheduled sends, syncs) and from ingest clients such as the
	// crawler; reads back the admin dashboard's System log page.
	TaskRuns interface {
		// Record stores a run. A terminal status makes it complete in one call;
		// "running" opens a row for Complete to close.
		Record(ctx context.Context, run entity.TaskRun) (entity.TaskRun, error)
		// Complete closes an open run with its outcome.
		Complete(ctx context.Context, id int64, outcome entity.TaskRun) (entity.TaskRun, error)
		// List returns a page of runs plus the total matching the same filters.
		List(ctx context.Context, q repo.TaskRunListQuery, offset, limit int) ([]entity.TaskRun, int, error)
		// Sources returns the distinct sources that have reported runs.
		Sources(ctx context.Context) ([]string, error)
		// Prune drops runs past the retention window, returning how many went.
		Prune(ctx context.Context) (int64, error)
		// Started opens a run in the running state and returns its id; 0 means
		// the record failed and Finish will be a no-op.
		Started(ctx context.Context, source, task string) (int64, error)
		// Finish closes a run opened by Started. Tolerates id 0.
		Finish(ctx context.Context, id int64, status, summary string, detail map[string]any, runErr error) error
	}

	// Viewer is the read-only surface behind sendmemes-web (/v1/viewer).
	// It exposes no delivery configuration and can change nothing but an
	// album's like count, so its credential is safe to hand to a public site.
	Viewer interface {
		// ListAlbums returns a page of browsable albums plus the total matching
		// q. Albums whose folder went missing are never listed.
		ListAlbums(ctx context.Context, q entity.ViewerAlbumQuery, offset, limit int) ([]entity.ViewerAlbum, int, error)
		// GetAlbum returns one album and its live media in reading order:
		// cover first, then natural filename order, videos included.
		GetAlbum(ctx context.Context, id int) (entity.ViewerAlbum, []entity.Image, error)
		// RandomAlbum picks one browsable album at random.
		RandomAlbum(ctx context.Context) (entity.Album, error)
		// Feed returns up to limit random files from across the library.
		Feed(ctx context.Context, limit int) ([]entity.Image, error)
		// LikeAlbum adds one to the album's positive_rating, the counter a
		// Discord reaction on a scheduled post also bumps.
		LikeAlbum(ctx context.Context, id int) error
		// SignMedia returns the expiry and signature authorizing one media URL.
		// <img> and <video> cannot send a header, so the URL itself carries
		// the credential, scoped to one file and one variant.
		SignMedia(imageID int, variant entity.MediaVariant) (exp int64, sig string)
		// VerifyMedia checks what SignMedia produced, expiry included.
		VerifyMedia(imageID int, variant entity.MediaVariant, exp int64, sig string) bool
		// OpenMedia streams one live file through this server.
		OpenMedia(ctx context.Context, imageID int, variant entity.MediaVariant, byteRange string) (repo.MediaStream, error)
		// AlbumFile returns one of a browsable album's sidecar files by name,
		// content included. entity.ErrViewerNotFound when there is none.
		AlbumFile(ctx context.Context, albumID int, name string) (entity.AlbumFile, error)
		// OpenAlbumFile streams one of a browsable album's sidecar files from
		// the media source, whatever its size or content, forwarding
		// byteRange. entity.ErrViewerNotFound when there is none.
		OpenAlbumFile(ctx context.Context, albumID int, name, byteRange string) (repo.MediaStream, error)
	}

	Admin interface {
		// ListAlbums returns paginated albums with embedded preview_url already resolved
		// (cover image when present, otherwise the lowest-id image in the album).
		ListAlbums(ctx context.Context, q repo.AlbumAdminListQuery, offset, limit int) ([]entity.Album, int, error)
		GetAlbum(ctx context.Context, id int) (entity.Album, error)
		CreateAlbum(ctx context.Context, e entity.AlbumEdit) (entity.Album, error)
		// UpdateAlbum writes one album. A nil Display or Attributes in e keeps
		// the album's own.
		UpdateAlbum(ctx context.Context, id int, e entity.AlbumEdit) (entity.Album, error)
		// UpdateAlbums lays one change over every album in ids and returns them
		// as saved. Every album is checked before any is written.
		UpdateAlbums(ctx context.Context, ids []int, change entity.AlbumBatchChange) ([]entity.Album, error)
		DeleteAlbum(ctx context.Context, id int) error
		// ListImages returns paginated images with embedded preview_url already resolved.
		ListImages(ctx context.Context, q repo.ImageAdminListQuery, offset, limit int) ([]entity.Image, int, error)
		GetImage(ctx context.Context, id int) (entity.Image, error)
		CreateImage(ctx context.Context, img entity.Image) (entity.Image, error)
		UpdateImage(ctx context.Context, img entity.Image) (entity.Image, error)
		DeleteImage(ctx context.Context, id int) error
		// Delivery rules CRUD.
		ListRules(ctx context.Context) ([]entity.DeliveryRule, error)
		GetRule(ctx context.Context, id int64) (entity.DeliveryRule, error)
		CreateRule(ctx context.Context, rule entity.DeliveryRule, actor string) (entity.DeliveryRule, error)
		UpdateRule(ctx context.Context, id int64, rule entity.DeliveryRule, actor string) (entity.DeliveryRule, error)
		DeleteRule(ctx context.Context, id int64, actor string) error
		// PreviewRule shows what a rule will do next: its upcoming fire times
		// and, for a scheduled rule, the history window and the albums its next
		// draw could pick with their odds. count is how many fire times (1-20,
		// default 5). Wraps entity.ErrRuleNotFound for an unknown id.
		PreviewRule(ctx context.Context, id int64, count int) (entity.RulePreview, error)
		// PreviewSchedule reports whether a schedule string parses, how it
		// reads and its next count fire times. Never fails: invalid input is
		// reported in the result.
		PreviewSchedule(interval string, count int) entity.SchedulePreview
		// Sync settings + manual trigger.
		GetSyncSettings(ctx context.Context) (entity.AppSettings, error)
		UpdateSyncSettings(ctx context.Context, interval, actor string) (entity.AppSettings, error)
		// GetOptions returns the runtime options (entity.AppOptions).
		GetOptions(ctx context.Context) (entity.AppOptions, error)
		// UpdateOptions applies a JSON merge of option fields and audits it.
		UpdateOptions(ctx context.Context, patch json.RawMessage, actor string) (entity.AppOptions, error)
		// UpdateMessageDefaults sets the app-wide message presentation defaults.
		UpdateMessageDefaults(ctx context.Context, style entity.MessageStyle, actor string) (entity.AppSettings, error)
		// TriggerSyncNow queues a pCloud sync as a background job and returns it.
		TriggerSyncNow(ctx context.Context, actor string) (entity.Job, error)
		// TestRule queues a preview of ruleID (styled exactly as that rule would
		// style it) as a background job. albumID 0 picks a random album.
		TestRule(ctx context.Context, ruleID int64, albumID int, actor string) (entity.Job, error)
		// BackfillCatalog queues a pass that posts every album catalog rule
		// ruleID's forum has no post for yet. Wraps entity.ErrNotCatalogRule
		// for a rule of another trigger type.
		BackfillCatalog(ctx context.Context, ruleID int64, actor string) (entity.Job, error)
		RecordAudit(ctx context.Context, actor, action, targetType, targetID string, metadata map[string]any) error
		// ListSyncEvents returns paginated sync discovery events, newest first.
		ListSyncEvents(ctx context.Context, offset, limit int) ([]entity.SyncEvent, int, error)
		// ListSyncEventMedia resolves one activity event's sampled file names to
		// image rows with preview URLs, so the dashboard can show what an event
		// was actually about instead of just naming files.
		ListSyncEventMedia(ctx context.Context, eventID int64) ([]entity.Image, error)
		// ListAlbumMedia returns an album's first `limit` live files with preview
		// URLs, cover first — what the dashboard's expanded album row shows.
		ListAlbumMedia(ctx context.Context, albumID, limit int) ([]entity.Image, error)
		// ListAlbumFiles returns an album's live sidecar files, content
		// included.
		ListAlbumFiles(ctx context.Context, albumID int) ([]entity.AlbumFile, error)
		// ListTaskRuns returns a page of the durable run log plus its total.
		ListTaskRuns(ctx context.Context, q repo.TaskRunListQuery, offset, limit int) ([]entity.TaskRun, int, error)
		// ListTaskRunSources returns the distinct sources that have reported runs.
		ListTaskRunSources(ctx context.Context) ([]string, error)
		// ListAuditLogs returns a page of the admin audit trail, newest first,
		// plus its total.
		ListAuditLogs(ctx context.Context, q repo.AuditLogListQuery, offset, limit int) ([]entity.AdminAuditLog, int, error)
		// ListAuditActions returns the distinct actions the audit trail holds.
		ListAuditActions(ctx context.Context) ([]string, error)
		// HasIngestAPIKey reports whether the run-reporting endpoint has a
		// credential in force. The key itself is never exposed.
		HasIngestAPIKey(ctx context.Context) (bool, error)
		// SetIngestAPIKey replaces that credential, returning whether one is now
		// in force. An empty key clears the stored value back to the env default.
		SetIngestAPIKey(ctx context.Context, key, actor string) (bool, error)
		GetSystemStatus(ctx context.Context) (entity.SystemStatus, error)
		// GetStats builds the dashboard's overview of the library: totals, the
		// split by top-level folder, a zero-filled daily activity series of
		// days days (1-365, default 30) ending today in tz (an IANA zone,
		// default UTC), two album rankings and the send-mode mix. Wraps
		// entity.ErrInvalidTimeZone for a tz it cannot resolve.
		GetStats(ctx context.Context, days int, tz string) (entity.StatsReport, error)
		// GetOverview builds the dashboard's landing page in one call:
		// today's sends in tz (done, failed and still to come before
		// midnight), the albums the next scheduled send most likely picks,
		// the last week's failed runs, health, library totals, a seven-day
		// activity series and the newest sync events. tz is resolved as
		// GetStats resolves it; wraps entity.ErrInvalidTimeZone for a tz it
		// cannot resolve.
		GetOverview(ctx context.Context, tz string) (entity.Overview, error)
		// ListJobs returns the most recent background jobs, newest first.
		ListJobs(ctx context.Context) []entity.Job
		// TriggerScheduleNow queues a random album send to channelID (empty = first
		// enabled scheduled rule's channel) as a background job and returns it.
		TriggerScheduleNow(ctx context.Context, channelID, actor string) (entity.Job, error)
		// SendAlbumTest queues a one-off preview for albumID to channelID (empty =
		// first enabled scheduled rule's channel) as a background job and returns it.
		SendAlbumTest(ctx context.Context, albumID int, channelID, actor string) (entity.Job, error)
	}
)
