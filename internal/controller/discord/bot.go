// Package discord implements Discord bot controller (entry layer).
package discord

import (
	"fmt"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/AaronCheng1996/sendmemes-discord-bot/config"
	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/usecase"
	"github.com/AaronCheng1996/sendmemes-discord-bot/pkg/logger"
	"github.com/bwmarrin/discordgo"
)

const (
	albumBatchSize = 10 // target images per Discord message / thread post
	// albumPoolSize is the number of images fetched upfront so that after
	// size-based trimming we still have candidates to refill back to albumBatchSize.
	albumPoolSize = albumBatchSize * 2

	// downloadTimeout is used for both pCloud downloads and Discord uploads.
	// Large albums can have multi-MB images; give plenty of headroom.
	downloadTimeout = 5 * time.Minute
)

// Bot holds Discord session and dependencies for graceful start/stop.
type Bot struct {
	cfg           *config.Config
	l             logger.Interface
	imagesUC      usecase.Images
	syncUC        usecase.Sync
	rulesUC       usecase.Rules
	appSettingsUC usecase.AppSettings
	runsUC        usecase.TaskRuns
	digestUC      usecase.Digests
	alertsUC      usecase.Alerts
	catalogUC     usecase.Catalog
	ratingsUC     usecase.Ratings
	commandsUC    usecase.CustomCommands
	syncReady     bool
	session       *discordgo.Session
	httpClient    *http.Client
	mu            sync.Mutex
	closed        bool
	stopCh        chan struct{}

	// noticeMu guards lastNotice, the per-channel timestamp that throttles
	// send-failure notices.
	noticeMu   sync.Mutex
	lastNotice map[string]time.Time

	// catalogMu serializes opening catalog posts, so a backfill and a sync
	// can never open two posts for one album. backfills holds the catalog
	// rules with a backfill running, under backfillMu.
	catalogMu  sync.Mutex
	backfillMu sync.Mutex
	backfills  map[int64]bool

	// pressedButtons holds the messages whose Full-album button was pressed
	// inside a thread and could not be taken off (see claimFullAlbumButton).
	pressedButtons sync.Map

	// ready is set once Discord has said Ready; registerMu keeps two
	// registrations of the slash commands from interleaving.
	ready      atomic.Bool
	registerMu sync.Mutex
}

// Deps is what the bot delegates to.
type Deps struct {
	Images      usecase.Images
	Sync        usecase.Sync
	Rules       usecase.Rules
	AppSettings usecase.AppSettings
	Runs        usecase.TaskRuns
	Digests     usecase.Digests
	Alerts      usecase.Alerts
	Catalog     usecase.Catalog
	Ratings     usecase.Ratings
	// Commands holds the commands added from the dashboard; nil leaves the
	// bot with its own.
	Commands usecase.CustomCommands
	// SyncReady reports whether the media source holds what it needs to sync
	// on a schedule. When it does not, the sync scheduler never starts; a sync
	// can still be triggered by hand.
	SyncReady bool
}

// NewBot creates a Discord bot that delegates to use cases.
func NewBot(cfg *config.Config, l logger.Interface, d *Deps) (*Bot, error) {
	s, err := discordgo.New("Bot " + cfg.Discord.Token)
	if err != nil {
		return nil, fmt.Errorf("discord NewSession: %w", err)
	}
	// IntentsGuilds populates the state cache with guilds and channels, which
	// is how uploadLimit learns a server's boost tier. It is not a privileged
	// intent, so it needs no approval in the developer portal.
	s.Identify.Intents = discordgo.IntentsGuilds |
		discordgo.IntentsGuildMessages |
		discordgo.IntentsDirectMessages |
		discordgo.IntentsGuildMessageReactions

	// discordgo defaults to 20 s — far too short for uploading many large images.
	s.Client = &http.Client{Timeout: downloadTimeout}

	b := &Bot{
		cfg:           cfg,
		l:             l,
		imagesUC:      d.Images,
		syncUC:        d.Sync,
		rulesUC:       d.Rules,
		appSettingsUC: d.AppSettings,
		runsUC:        d.Runs,
		digestUC:      d.Digests,
		alertsUC:      d.Alerts,
		catalogUC:     d.Catalog,
		ratingsUC:     d.Ratings,
		commandsUC:    d.Commands,
		syncReady:     d.SyncReady,
		session:       s,
		// Separate client for pCloud downloads (same generous timeout).
		httpClient: &http.Client{Timeout: downloadTimeout},
		stopCh:     make(chan struct{}),
		lastNotice: make(map[string]time.Time),
		backfills:  make(map[int64]bool),
	}
	s.AddHandler(b.handleReady)
	s.AddHandler(b.handleMessageCreate)
	s.AddHandler(b.handleInteractionCreate)
	s.AddHandler(b.handleReactionAdd)
	return b, nil
}

// Open starts the Discord connection (non-blocking).
func (b *Bot) Open() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return nil
	}
	return b.session.Open()
}

// Start opens the connection and launches background goroutines.
func (b *Bot) Start() {
	go func() {
		if err := b.Open(); err != nil {
			b.l.Error(fmt.Errorf("discord Open: %w", err))
		}
	}()
	go b.runSyncScheduler()
	go b.runScheduleManager()
	go b.runTaskRunRetention()
}

// Close shuts down the bot and stops all schedulers.
func (b *Bot) Close() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return nil
	}
	b.closed = true
	close(b.stopCh)
	return b.session.Close()
}

// vlog emits an info log only when DISCORD_VERBOSE_LOG is enabled.
// Use this for per-request and per-batch operational messages.
func (b *Bot) vlog(format string, args ...interface{}) {
	if b.cfg.Discord.VerboseLog {
		b.l.Info(format, args...)
	}
}
