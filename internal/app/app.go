// Package app configures and runs application.
package app

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/AaronCheng1996/sendmemes-discord-bot/config"
	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/controller/discord"
	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/controller/restapi"
	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/repo/mediasource"
	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/repo/persistent"
	adminuc "github.com/AaronCheng1996/sendmemes-discord-bot/internal/usecase/admin"
	alertsuc "github.com/AaronCheng1996/sendmemes-discord-bot/internal/usecase/alerts"
	annotationsuc "github.com/AaronCheng1996/sendmemes-discord-bot/internal/usecase/annotations"
	apikeysuc "github.com/AaronCheng1996/sendmemes-discord-bot/internal/usecase/apikeys"
	appsettingsuc "github.com/AaronCheng1996/sendmemes-discord-bot/internal/usecase/appsettings"
	cataloguc "github.com/AaronCheng1996/sendmemes-discord-bot/internal/usecase/catalog"
	commandsuc "github.com/AaronCheng1996/sendmemes-discord-bot/internal/usecase/commands"
	digestuc "github.com/AaronCheng1996/sendmemes-discord-bot/internal/usecase/digest"
	eventsuc "github.com/AaronCheng1996/sendmemes-discord-bot/internal/usecase/events"
	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/usecase/images"
	imagetextuc "github.com/AaronCheng1996/sendmemes-discord-bot/internal/usecase/imagetext"
	jobsuc "github.com/AaronCheng1996/sendmemes-discord-bot/internal/usecase/jobs"
	ratingsuc "github.com/AaronCheng1996/sendmemes-discord-bot/internal/usecase/ratings"
	rulesuc "github.com/AaronCheng1996/sendmemes-discord-bot/internal/usecase/rules"
	syncuc "github.com/AaronCheng1996/sendmemes-discord-bot/internal/usecase/sync"
	taskrunsuc "github.com/AaronCheng1996/sendmemes-discord-bot/internal/usecase/taskruns"
	vieweruc "github.com/AaronCheng1996/sendmemes-discord-bot/internal/usecase/viewer"
	webhooksuc "github.com/AaronCheng1996/sendmemes-discord-bot/internal/usecase/webhooks"
	"github.com/AaronCheng1996/sendmemes-discord-bot/pkg/httpserver"
	"github.com/AaronCheng1996/sendmemes-discord-bot/pkg/logger"
	"github.com/AaronCheng1996/sendmemes-discord-bot/pkg/postgres"
)

// Run creates objects via constructors.
func Run(cfg *config.Config) { //nolint: gocyclo,cyclop,funlen,gocritic,nolintlint
	l := logger.New(cfg.Log.Level)

	// Repository
	pg, err := postgres.New(cfg.PG.URL, postgres.MaxPoolSize(cfg.PG.PoolMax))
	if err != nil {
		l.Fatal(fmt.Errorf("app - Run - postgres.New: %w", err))
	}
	defer pg.Close()

	// Repos: images & albums
	imagesRepo := persistent.NewImagesRepo(pg, cfg.Media.CoverNames...)
	albumsRepo := persistent.NewAlbumsRepo(pg)
	deliveryRulesRepo := persistent.NewDeliveryRulesRepo(pg)
	appSettingsRepo := persistent.NewAppSettingsRepo(pg)
	adminAuditRepo := persistent.NewAdminAuditRepo(pg)
	syncEventsRepo := persistent.NewSyncEventsRepo(pg)
	taskRunsRepo := persistent.NewTaskRunsRepo(pg)
	digestRepo := persistent.NewDigestRepo(pg)
	systemRepo := persistent.NewSystemRepo(pg)
	statsRepo := persistent.NewStatsRepo(pg)
	imageTextsRepo := persistent.NewImageTextsRepo(pg)
	catalogPostsRepo := persistent.NewCatalogPostsRepo(pg)
	ratedMessagesRepo := persistent.NewRatedMessagesRepo(pg)
	albumFilesRepo := persistent.NewAlbumFilesRepo(pg)

	// Operator alerts come first: the media source and the run log both
	// report to them. The bot is attached as their poster once it exists.
	appSettingsUseCase := appsettingsuc.New(appSettingsRepo, cfg.PCloud.SyncInterval, cfg.Ingest.APIKey)
	alertsUseCase := alertsuc.New(appSettingsUseCase, cfg.Discord.AlertChannelID, l)

	defer alertsUseCase.Close()

	// The event outbox: syncs, album edits, runs and alerts publish to it;
	// webhooks and the feeds read it.
	eventsUseCase := eventsuc.New(persistent.NewEventsRepo(pg), l)
	alertsUseCase.SetPublisher(eventsUseCase)

	// MediaSource (whichever kind MEDIA_SOURCE selects) + sync use case
	sourceKind, err := mediasource.Selected(cfg)
	if err != nil {
		l.Fatal(fmt.Errorf("app - Run - %w", err))
	}

	mediaSourceName := sourceKind.Name

	mediaSource, err := sourceKind.Build(context.Background(), cfg)
	if err != nil {
		l.Fatal(fmt.Errorf("app - Run - build %s media source: %w", mediaSourceName, err))
	}

	mediaSource = alertsuc.WatchSource(mediaSource, mediaSourceName, alertsUseCase)
	// Validate the configured default album send mode once, fail fast on garbage.
	defaultSendMode, err := entity.ParseAlbumSendMode(cfg.Discord.AlbumDefaultSendMode)
	if err != nil {
		l.Fatal(fmt.Errorf("app - Run - invalid ALBUM_DEFAULT_SEND_MODE: %w", err))
	}
	syncUseCase := syncuc.New(mediaSource, mediaSourceName, albumsRepo, imagesRepo, syncEventsRepo, defaultSendMode)
	syncUseCase.SetPublisher(eventsUseCase)
	syncUseCase.SetAlbumFiles(albumFilesRepo)
	syncUseCase.SetSettings(appSettingsUseCase)

	// Use-Case: images, delivery rules, app settings
	imagesUseCase := images.New(imagesRepo, albumsRepo, mediaSource, cfg.HTTP.PublicURL)
	imagesUseCase.SetPublisher(eventsUseCase)
	rulesUseCase := rulesuc.New(deliveryRulesRepo)
	taskRunsUseCase := taskrunsuc.New(taskRunsRepo, taskrunsuc.WithObserver(alertsUseCase), taskrunsuc.WithObserver(eventsUseCase))
	digestUseCase := digestuc.New(digestRepo)
	catalogUseCase := cataloguc.New(catalogPostsRepo)
	ratingsUseCase := ratingsuc.New(ratedMessagesRepo, catalogPostsRepo, albumsRepo, appSettingsUseCase)
	ratingsUseCase.SetPublisher(eventsUseCase)

	// Seed env-derived defaults once (no-op when rows already exist).
	seedCtx := context.Background()
	if err = appSettingsUseCase.EnsureSeeded(seedCtx); err != nil {
		l.Error(fmt.Errorf("app - Run - appSettings seed: %w", err))
	}
	if err = rulesUseCase.EnsureSeeded(seedCtx, defaultRulesFromEnv(cfg)); err != nil {
		l.Error(fmt.Errorf("app - Run - rules seed: %w", err))
	}

	// Commands added from the dashboard: the bot runs them, and registers its
	// slash commands again after every edit.
	customCommandsUseCase := commandsuc.New(persistent.NewCustomCommandsRepo(pg), discord.CommandNames(), l)

	// Discord Bot
	discordBot, err := discord.NewBot(cfg, l, &discord.Deps{
		Images:      imagesUseCase,
		Sync:        syncUseCase,
		Rules:       rulesUseCase,
		AppSettings: appSettingsUseCase,
		Runs:        taskRunsUseCase,
		Digests:     digestUseCase,
		Alerts:      alertsUseCase,
		Catalog:     catalogUseCase,
		Ratings:     ratingsUseCase,
		Commands:    customCommandsUseCase,
		SyncReady:   sourceKind.Ready(cfg),
	})
	if err != nil {
		l.Fatal(fmt.Errorf("app - Run - discord.NewBot: %w", err))
	}

	alertsUseCase.SetPoster(discordBot)
	customCommandsUseCase.SetOnChange(discordBot.ReloadCommands)
	discordBot.Start()
	jobsManager := jobsuc.New()
	viewerUseCase := vieweruc.New(albumsRepo, imagesRepo, imagesUseCase, mediaSource,
		vieweruc.NewSigner(cfg.Viewer.APIKey, vieweruc.DefaultMediaURLWindow))
	viewerUseCase.SetAlbumFiles(albumFilesRepo)
	imageTextUseCase := imagetextuc.New(imageTextsRepo, imagesRepo, mediaSource, taskRunsRepo, adminAuditRepo)
	annotationsUseCase := annotationsuc.New(persistent.NewAnnotationsRepo(pg), imagesRepo, mediaSource, adminAuditRepo)
	adminUseCase := adminuc.New(albumsRepo, imagesRepo, imagesUseCase, rulesUseCase, appSettingsUseCase, adminAuditRepo, syncEventsRepo, taskRunsUseCase, systemRepo, statsRepo, discordBot, jobsManager, defaultSendMode,
		adminuc.WithAlerts(alertsUseCase), adminuc.WithCatalog(catalogUseCase), adminuc.WithPublisher(eventsUseCase),
		adminuc.WithAlbumFiles(albumFilesRepo))

	// Webhooks are delivered by one goroutine until shutdown.
	webhooksUseCase := webhooksuc.New(persistent.NewWebhooksRepo(pg), eventsUseCase, alertsUseCase, l)
	webhookCtx, stopWebhooks := context.WithCancel(context.Background())
	webhooksDone := make(chan struct{})

	go func() {
		defer close(webhooksDone)
		webhooksUseCase.Run(webhookCtx)
	}()

	// HTTP Server (REST API)
	httpServer := httpserver.New(l,
		httpserver.Port(cfg.HTTP.Port),
		httpserver.Prefork(cfg.HTTP.UsePreforkMode),
		httpserver.WriteTimeout(cfg.HTTP.WriteTimeout),
	)
	apiKeysUseCase := apikeysuc.New(persistent.NewAPIKeysRepo(pg))
	restapi.NewRouter(httpServer.App, cfg, &restapi.Deps{
		Admin: adminUseCase, Viewer: viewerUseCase, Runs: taskRunsUseCase, Settings: appSettingsUseCase,
		Alerts: alertsUseCase, ImageText: imageTextUseCase, APIKeys: apiKeysUseCase,
		Events: eventsUseCase, Webhooks: webhooksUseCase, Annotations: annotationsUseCase,
		CustomCommands: customCommandsUseCase,
	}, l)
	httpServer.Start()

	// Waiting signal
	interrupt := make(chan os.Signal, 1)
	signal.Notify(interrupt, os.Interrupt, syscall.SIGTERM)

	select {
	case s := <-interrupt:
		l.Info("app - Run - signal: %s", s.String())
	case err = <-httpServer.Notify():
		l.Error(fmt.Errorf("app - Run - httpServer.Notify: %w", err))
	}

	// Shutdown
	if err = discordBot.Close(); err != nil {
		l.Error(fmt.Errorf("app - Run - discordBot.Close: %w", err))
	}
	if err = httpServer.Shutdown(); err != nil {
		l.Error(fmt.Errorf("app - Run - httpServer.Shutdown: %w", err))
	}

	stopWebhooks()
	<-webhooksDone
}

// defaultRulesFromEnv builds the seed delivery rules from env configuration:
// a scheduled rule from DISCORD_CHANNEL_ID and new_album/new_files rules from
// DISCORD_NOTIFY_CHANNEL_ID. Only seeded once, when no rules exist yet.
func defaultRulesFromEnv(cfg *config.Config) []entity.DeliveryRule {
	var rules []entity.DeliveryRule
	if strings.TrimSpace(cfg.Discord.SendChannelID) != "" {
		rules = append(rules, entity.DeliveryRule{
			Name:         "Scheduled (env)",
			GuildID:      cfg.Discord.GuildID,
			TriggerType:  entity.TriggerScheduled,
			ChannelID:    cfg.Discord.SendChannelID,
			SendInterval: cfg.Discord.SendInterval,
			HistorySize:  cfg.Discord.SendHistorySize,
			Enabled:      true,
		})
	}
	if strings.TrimSpace(cfg.Discord.NotifyChannelID) != "" {
		rules = append(rules,
			entity.DeliveryRule{
				Name: "New albums (env)", GuildID: cfg.Discord.GuildID,
				TriggerType: entity.TriggerNewAlbum, ChannelID: cfg.Discord.NotifyChannelID, Enabled: true,
			},
			entity.DeliveryRule{
				Name: "New files (env)", GuildID: cfg.Discord.GuildID,
				TriggerType: entity.TriggerNewFiles, ChannelID: cfg.Discord.NotifyChannelID, Enabled: true,
			},
		)
	}
	return rules
}
