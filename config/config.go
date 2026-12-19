package config

import (
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/caarlos0/env/v11"
)

type (
	// Config -.
	Config struct {
		App     App
		HTTP    HTTP
		Log     Log
		PG      PG
		Admin   Admin
		Ingest  Ingest
		Viewer  Viewer
		Ext     Ext
		Discord Discord
		PCloud  PCloud
		Media   Media
		Metrics Metrics
	}

	// App -.
	App struct {
		Name    string `env:"APP_NAME,required"`
		Version string `env:"APP_VERSION,required"`
	}

	// HTTP -.
	HTTP struct {
		Port           string `env:"HTTP_PORT,required"`
		UsePreforkMode bool   `env:"HTTP_USE_PREFORK_MODE" envDefault:"false"`
		PublicURL      string `env:"HTTP_PUBLIC_URL" envDefault:"http://localhost:8080"` // base URL for Discord embed image resolution
		// WriteTimeout bounds how long one response may take to write out. The
		// viewer streams videos through this server, and a phone on a slow
		// link legitimately takes minutes over one — the old fixed 5s cut
		// every such stream off mid-play.
		WriteTimeout time.Duration `env:"HTTP_WRITE_TIMEOUT" envDefault:"10m"`
	}

	// Log -.
	Log struct {
		Level string `env:"LOG_LEVEL,required"`
	}

	// PG -.
	PG struct {
		PoolMax  int    `env:"PG_POOL_MAX,required"`
		URL      string `env:"PG_URL"` // optional; if empty, built from POSTGRES_* below
		User     string `env:"POSTGRES_USER"`
		Password string `env:"POSTGRES_PASSWORD"`
		Host     string `env:"POSTGRES_HOST" envDefault:"localhost"`
		Port     string `env:"POSTGRES_PORT" envDefault:"5432"`
		DB       string `env:"POSTGRES_DB" envDefault:"sendmemes"`
		SSLMode  string `env:"POSTGRES_SSL_MODE" envDefault:"disable"`
	}

	// Discord -.
	Discord struct {
		Token         string `env:"DISCORD_TOKEN,required"`
		ApplicationID string `env:"DISCORD_APPLICATION_ID"`
		GuildID       string `env:"DISCORD_GUILD_ID"`
		// SendChannelID is the channel for scheduled periodic album sends.
		SendChannelID string `env:"DISCORD_CHANNEL_ID"`
		// NotifyChannelID is the channel for "new content discovered" sync
		// notifications. Empty disables them. Per-guild DB override lives in
		// discord_schedule_settings.notify_channel_id.
		NotifyChannelID string `env:"DISCORD_NOTIFY_CHANNEL_ID"`
		// AlertChannelID is where operator alerts go (failed runs, an empty
		// sync, rejected source credentials) until a channel is stored from
		// the dashboard. Empty with none stored disables them.
		AlertChannelID string `env:"DISCORD_ALERT_CHANNEL_ID"`
		// SendInterval is how often to push a random album (Go duration string, e.g. "6h").
		SendInterval string `env:"DISCORD_SEND_INTERVAL" envDefault:"6h"`
		// SendHistorySize is the number of most-recently-sent albums to exclude from
		// the next scheduled send.  When total albums ≤ SendHistorySize, the history
		// resets automatically (all albums become eligible again).  Default 10.
		SendHistorySize int `env:"DISCORD_SEND_HISTORY_SIZE" envDefault:"10"`
		// VerboseLog enables info-level logging for every bot request and scheduled
		// send (received, completed, per-batch progress for full_album).
		VerboseLog bool `env:"DISCORD_VERBOSE_LOG" envDefault:"true"`
		// AlbumDefaultSendMode is the send_mode assigned to albums created by the
		// pCloud sync and to admin CreateAlbum calls that omit a mode. Validated at
		// startup; one of Order/Random/Single/Video/Custom.
		AlbumDefaultSendMode string `env:"ALBUM_DEFAULT_SEND_MODE" envDefault:"Random"`
		// UploadLimitMB is the per-message attachment budget in MB, and the
		// floor for it: when the target server's boost level grants more, that
		// wins instead. Discord's own cap has moved twice (25 MB down to 10 MB
		// in Sept 2024, back up to 20 MB in Aug 2026), so it is configurable
		// rather than compiled in. Set it to your account tier's limit:
		// 20 free, 50 Nitro Basic, 500 Nitro.
		UploadLimitMB int `env:"DISCORD_UPLOAD_LIMIT_MB" envDefault:"20"`
		// FullAlbumPageThreshold is the album size above which a full-album post
		// is split into pages behind a "post more" button. Albums at or below it
		// are posted in one go. Zero or negative disables paging entirely.
		FullAlbumPageThreshold int `env:"FULL_ALBUM_PAGE_THRESHOLD" envDefault:"200"`
		// FullAlbumPageSize is how many images one such page carries. Values below
		// 1 fall back to fullAlbumPageSizeFallback.
		FullAlbumPageSize int `env:"FULL_ALBUM_PAGE_SIZE" envDefault:"100"`
	}

	// Admin controls privileged API access.
	Admin struct {
		APIKey string `env:"ADMIN_API_KEY"`
	}

	// Ingest controls the write-only run-reporting API used by external
	// clients (the crawler). Separate from the admin key on purpose: those
	// clients run elsewhere, and this credential can only append run records.
	// Unset leaves the /v1/runs routes rejecting everything.
	Ingest struct {
		APIKey string `env:"INGEST_API_KEY"`
	}

	// Viewer controls the read-only API sendmemes-web browses through (/v1/viewer/*). Unset
	// leaves every viewer route rejecting requests, the same way an unset
	// admin key does.
	Viewer struct {
		APIKey string `env:"VIEWER_API_KEY"`
	}

	// Ext lists pages of other services that the dashboard shows in a frame.
	// Each is served through the bot at /v1/ext/<name>/, behind the admin
	// key, so it needs no port or address of its own. A JSON list:
	// [{"name":"curator","title":"Curator","url":"http://curator:8080"}].
	Ext struct {
		Pages ExtPages `env:"EXT_PAGES"`
	}

	// PCloud holds credentials and settings for the pCloud integration.
	// Auth priority: PCLOUD_ACCESS_TOKEN > PCLOUD_USERNAME + PCLOUD_PASSWORD.
	// Note: pCloud does not support 2FA via API. Disable 2FA on the account if using username/password.
	PCloud struct {
		AccessToken string `env:"PCLOUD_ACCESS_TOKEN"`
		// TokenType selects how AccessToken is sent to pCloud:
		//   "session" (default) — sent as auth=   (pcauth cookie / userinfo getauth)
		//   "oauth"             — sent as access_token=  (token from a registered pCloud OAuth app)
		TokenType string `env:"PCLOUD_TOKEN_TYPE" envDefault:"session"`
		Username  string `env:"PCLOUD_USERNAME"`
		Password  string `env:"PCLOUD_PASSWORD"`
		// RootFolderIDs is a comma-separated list of pCloud folder IDs to sync (e.g. "26096342557,26083978164").
		RootFolderIDs []int64 `env:"CLOUD_MAIN_FOLDER_ID"`
		// APIEndpoint is the pCloud REST base URL. Use https://eapi.pcloud.com for EU accounts.
		APIEndpoint  string `env:"PCLOUD_API_ENDPOINT" envDefault:"https://api.pcloud.com"`
		SyncInterval string `env:"PCLOUD_SYNC_INTERVAL" envDefault:"1h"`
	}

	// Media selects and configures the MediaSource the bot syncs from.
	Media struct {
		// Source is "pcloud" (default, backward compatible), "local" or
		// "http".
		Source string `env:"MEDIA_SOURCE" envDefault:"pcloud"`
		// LocalRoot is the directory walked and served when Source is "local"
		// (e.g. a mounted ./media:/media volume).
		LocalRoot string `env:"MEDIA_LOCAL_ROOT" envDefault:"/media"`
		// HTTPIndexURL is the JSON index read when Source is "http", and
		// HTTPToken the bearer token sent with it (and with nothing else).
		HTTPIndexURL string `env:"MEDIA_HTTP_INDEX_URL"`
		HTTPToken    string `env:"MEDIA_HTTP_TOKEN"`
		// CoverNames are the file names, without extension, that mark an
		// album's cover image. Matched case-insensitively.
		CoverNames []string `env:"ALBUM_COVER_NAMES" envDefault:"cover,_cover" envSeparator:","`
	}

	// Metrics -.
	Metrics struct {
		Enabled bool `env:"METRICS_ENABLED" envDefault:"true"`
	}
)

// NewConfig returns app config.
func NewConfig() (*Config, error) {
	cfg := &Config{}
	if err := env.Parse(cfg); err != nil {
		return nil, fmt.Errorf("config error: %w", err)
	}

	if cfg.PG.URL == "" {
		if cfg.PG.User == "" || cfg.PG.Password == "" {
			return nil, fmt.Errorf("config error: when PG_URL is not set, POSTGRES_USER and POSTGRES_PASSWORD are required")
		}
		cfg.PG.URL = buildPGURL(&cfg.PG)
	}

	return cfg, nil
}

// buildPGURL builds postgres connection URL from POSTGRES_* env (shared_env style).
func buildPGURL(pg *PG) string {
	u := &url.URL{
		Scheme:   "postgres",
		User:     url.UserPassword(pg.User, pg.Password),
		Host:     pg.Host + ":" + pg.Port,
		Path:     "/" + pg.DB,
		RawQuery: "sslmode=" + url.QueryEscape(pg.SSLMode),
	}
	return u.String()
}

// SourceName is Media.Source as every consumer reads it: trimmed, lower case,
// and "pcloud" when unset.
func (m Media) SourceName() string {
	if s := strings.ToLower(strings.TrimSpace(m.Source)); s != "" {
		return s
	}

	return "pcloud"
}
