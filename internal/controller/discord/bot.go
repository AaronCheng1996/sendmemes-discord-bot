// Package discord implements Discord bot controller (entry layer).
package discord

import (
	"fmt"
	"net/http"
	"sync"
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
	session       *discordgo.Session
	httpClient    *http.Client
	mu            sync.Mutex
	closed        bool
	stopCh        chan struct{}

	// Reaction-feedback tracking for scheduled-send messages.
	// reactMap holds messageID → albumID for the most recent reactMapMaxSize sends.
	// reactQueue is a FIFO used to evict the oldest entry when the map is full.
	reactMu    sync.RWMutex
	reactMap   map[string]int
	reactQueue []string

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
}

// NewBot creates a Discord bot that delegates to use cases.
func NewBot(
	cfg *config.Config,
	l logger.Interface,
	imagesUC usecase.Images,
	syncUC usecase.Sync,
	rulesUC usecase.Rules,
	appSettingsUC usecase.AppSettings,
	runsUC usecase.TaskRuns,
	digestUC usecase.Digests,
	alertsUC usecase.Alerts,
	catalogUC usecase.Catalog,
) (*Bot, error) {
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
		imagesUC:      imagesUC,
		syncUC:        syncUC,
		rulesUC:       rulesUC,
		appSettingsUC: appSettingsUC,
		runsUC:        runsUC,
		digestUC:      digestUC,
		alertsUC:      alertsUC,
		catalogUC:     catalogUC,
		session:       s,
		// Separate client for pCloud downloads (same generous timeout).
		httpClient: &http.Client{Timeout: downloadTimeout},
		stopCh:     make(chan struct{}),
		reactMap:   make(map[string]int),
		reactQueue: make([]string, 0, reactMapMaxSize),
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
