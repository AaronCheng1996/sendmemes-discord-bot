// Package v1 implements routing paths. Each services in own file.
package restapi

import (
	"net/http"

	"github.com/AaronCheng1996/sendmemes-discord-bot/config"
	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/controller/restapi/extpages"
	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/controller/restapi/middleware"
	v1 "github.com/AaronCheng1996/sendmemes-discord-bot/internal/controller/restapi/v1"
	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/usecase"
	"github.com/AaronCheng1996/sendmemes-discord-bot/pkg/logger"
	"github.com/AaronCheng1996/sendmemes-discord-bot/sample"
	"github.com/ansrivas/fiberprometheus/v2"
	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/cors"
)

// Deps are the use cases the REST API serves.
type Deps struct {
	Admin     usecase.Admin
	Viewer    usecase.Viewer
	Runs      usecase.TaskRuns
	Settings  usecase.AppSettings
	Alerts    usecase.Alerts
	ImageText usecase.ImageText
	// APIKeys checks per-client keys. Nil leaves only the single ingest key.
	APIKeys usecase.APIKeys
	// Events serves the event feeds and Webhooks their management; nil
	// leaves those routes out.
	Events   usecase.Events
	Webhooks usecase.Webhooks
	// Annotations serves annotation workers; nil leaves those routes out.
	Annotations usecase.Annotations
	// CustomCommands serves the dashboard's Discord commands; nil leaves
	// those routes out.
	CustomCommands usecase.CustomCommands
}

// NewRouter -.
func NewRouter(app *fiber.App, cfg *config.Config, d *Deps, l logger.Interface) {
	// Options
	app.Use(cors.New(cors.Config{
		AllowOrigins: "*",
		AllowHeaders: "Origin, Content-Type, Accept, Range, X-Admin-Key, X-API-Key, X-Ingest-Key, X-Viewer-Key, Authorization",
		AllowMethods: "GET, POST, PUT, PATCH, DELETE, OPTIONS",
	}))
	app.Use(middleware.Logger(l))
	app.Use(middleware.Recovery(l))

	// Prometheus metrics
	if cfg.Metrics.Enabled {
		prometheus := fiberprometheus.New(cfg.App.Name)
		prometheus.RegisterAt(app, "/metrics")
		app.Use(prometheus.Middleware)
	}

	// K8s probe
	app.Get("/healthz", func(ctx *fiber.Ctx) error { return ctx.SendStatus(http.StatusOK) })

	// Embedded sample image for default /image
	app.Get("/assets/sample/image.png", func(ctx *fiber.Ctx) error {
		ctx.Set("Content-Type", "image/png")
		return ctx.Send(sample.ImagePNG)
	})

	// Static media route, only registered when MEDIA_SOURCE=local.
	registerLocalMediaRoute(app, cfg)

	// Routers
	ext := extpages.New(cfg.Ext.Pages, cfg.Admin.APIKey, l)

	apiV1Group := app.Group("/v1")
	{
		adminGroup := apiV1Group.Group("/admin", middleware.AdminAPIKey(cfg.Admin.APIKey))
		v1.NewAdminRoutes(adminGroup, d.Admin, l)
		ext.AdminRoutes(adminGroup)
		v1.NewAlertRoutes(adminGroup, d.Alerts, d.Admin, l)
		v1.NewImageTextAdminRoutes(adminGroup, d.ImageText, l)
		if d.APIKeys != nil {
			v1.NewAPIKeyRoutes(adminGroup, d.APIKeys, d.Admin, l)
		}
		if d.Webhooks != nil {
			v1.NewWebhookRoutes(adminGroup, d.Webhooks, d.Admin, l)
		}
		if d.Annotations != nil {
			v1.NewAnnotationAdminRoutes(adminGroup, d.Annotations, l)
		}
		if d.CustomCommands != nil {
			v1.NewCustomCommandRoutes(adminGroup, d.CustomCommands, d.Admin, l)
		}

		viewerGroup := apiV1Group.Group("/viewer")
		v1.NewViewerMediaRoute(viewerGroup, d.Viewer, l) // signed URLs, no key
		viewerKeyed := viewerGroup.Group("", middleware.ViewerAPIKey(cfg.Viewer.APIKey))
		v1.NewViewerRoutes(viewerKeyed, d.Viewer, l)
		v1.NewImageTextViewerRoutes(viewerKeyed, d.ImageText, l)
		if d.Events != nil {
			v1.NewViewerEventRoute(viewerKeyed, d.Events, l)
		}
		if d.Annotations != nil {
			v1.NewAnnotationViewerRoutes(viewerKeyed, d.Annotations, l)
		}

		// External clients: each route takes a key carrying its scope, or the
		// single ingest key where that has always worked. The check is on the
		// route itself, not on a prefix group, so it cannot leak onto routes
		// registered after it.
		v1.NewIngestRoutes(apiV1Group, d.Runs, scopeGuard(entity.ScopeRunsWrite, d), l)
		v1.NewImageTextIngestRoutes(apiV1Group, d.ImageText, scopeGuard(entity.ScopeImageTextWork, d), l)
		if d.Events != nil {
			v1.NewEventFeedRoute(apiV1Group, d.Events, scopeGuard(entity.ScopeEventsRead, d), l)
		}
		if d.Annotations != nil {
			v1.NewAnnotationIngestRoutes(apiV1Group, d.Annotations, scopeGuard(entity.ScopeAnnotationsWork, d), l)
		}

		// Pages of other services, opened by a ticket from the admin routes
		// above and checked by their own cookie, not by any key.
		ext.Routes(apiV1Group)
	}
}

// scopeGuard checks a request for a key that may act within scope.
func scopeGuard(scope entity.APIScope, d *Deps) fiber.Handler {
	var auth middleware.Authenticator
	if d.APIKeys != nil {
		auth = d.APIKeys.Authenticate
	}

	var legacy middleware.KeyResolver
	if d.Settings != nil {
		legacy = d.Settings.GetIngestAPIKey
	}

	return middleware.Scoped(scope, legacy, auth)
}
