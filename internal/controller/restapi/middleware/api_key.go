package middleware

import (
	"context"
	"crypto/subtle"
	"slices"
	"strings"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
	"github.com/gofiber/fiber/v2"
)

// AdminAPIKey validates the configured admin key from header.
func AdminAPIKey(apiKey string) func(c *fiber.Ctx) error {
	return APIKey(apiKey, "X-Admin-Key", "admin api key")
}

// ViewerAPIKey validates sendmemes-web's read-only key. It is a third
// credential, separate from the admin key, because it is meant to live on a
// phone: losing it should expose the library for reading, nothing more.
func ViewerAPIKey(apiKey string) func(c *fiber.Ctx) error {
	return APIKey(apiKey, "X-Viewer-Key", "viewer api key")
}

// ClientLocal is the fiber Locals key under which Scoped leaves the name of
// the API key that was let in ("ingest" for the single ingest key).
const ClientLocal = "api_client"

// KeyResolver returns the single ingest key, resolved per request so a
// rotation from the dashboard takes effect at once.
type KeyResolver func(ctx context.Context) (string, error)

// Authenticator returns the live per-client key a presented secret belongs to.
type Authenticator func(ctx context.Context, secret string) (entity.APIKey, bool, error)

// Scoped lets a request through when it presents a key that may act within
// scope: a per-client key carrying the scope, or the single ingest key for
// the scopes it has always opened (entity.LegacyIngestScopes).
//
// These are deliberately separate credentials from the admin key: an external
// client runs elsewhere (the crawler, the OCR sidecar), and a leaked key
// should open what that client calls, not rewrite delivery rules or delete
// albums. A known key without the scope gets 403, so a client can tell "wrong
// key" from "key not allowed here".
func Scoped(scope entity.APIScope, legacy KeyResolver, auth Authenticator) fiber.Handler {
	legacyOpens := slices.Contains(entity.LegacyIngestScopes(), scope)

	return func(ctx *fiber.Ctx) error {
		got := presentedKey(ctx, "X-API-Key", "X-Ingest-Key")
		if got == "" {
			return fiber.NewError(fiber.StatusUnauthorized, "missing api key")
		}

		if legacyOpens && legacy != nil {
			ok, err := matchesLegacy(ctx, legacy, got)
			if err != nil {
				return err
			}

			if ok {
				ctx.Locals(ClientLocal, "ingest")
				return ctx.Next()
			}
		}

		name, err := clientKey(ctx, auth, got, scope)
		if err != nil {
			return err
		}

		ctx.Locals(ClientLocal, name)

		return ctx.Next()
	}
}

// clientKey checks got as a per-client key allowed scope and returns its name.
func clientKey(ctx *fiber.Ctx, auth Authenticator, got string, scope entity.APIScope) (string, error) {
	if auth == nil {
		return "", fiber.NewError(fiber.StatusUnauthorized, "invalid api key")
	}

	key, found, err := auth(ctx.UserContext(), got)
	if err != nil {
		return "", fiber.NewError(fiber.StatusServiceUnavailable, "could not check the api key")
	}

	if !found {
		return "", fiber.NewError(fiber.StatusUnauthorized, "invalid api key")
	}

	if !key.Allows(scope) {
		return "", fiber.NewError(fiber.StatusForbidden, "this api key may not "+string(scope))
	}

	return key.Name, nil
}

// matchesLegacy reports whether got is the single ingest key.
func matchesLegacy(ctx *fiber.Ctx, legacy KeyResolver, got string) (bool, error) {
	key, err := legacy(ctx.UserContext())
	if err != nil {
		// A settings lookup that fails must not read as a bad credential: the
		// client would treat 401 as "rotate your key" and never retry.
		return false, fiber.NewError(fiber.StatusServiceUnavailable, "could not resolve the ingest api key")
	}

	return key != "" && subtle.ConstantTimeCompare([]byte(got), []byte(key)) == 1, nil
}

// presentedKey reads the credential from the first of headers that is set,
// else from a Bearer Authorization header.
func presentedKey(ctx *fiber.Ctx, headers ...string) string {
	for _, h := range headers {
		if got := strings.TrimSpace(ctx.Get(h)); got != "" {
			return got
		}
	}

	auth := strings.TrimSpace(ctx.Get("Authorization"))
	const prefix = "Bearer "
	if strings.HasPrefix(auth, prefix) {
		return strings.TrimSpace(strings.TrimPrefix(auth, prefix))
	}

	return ""
}

// APIKey compares the credential in header (or a Bearer Authorization header)
// against apiKey in constant time. An unconfigured key rejects everything
// rather than opening the route.
func APIKey(apiKey, header, label string) func(c *fiber.Ctx) error {
	return func(ctx *fiber.Ctx) error {
		if apiKey == "" {
			return fiber.NewError(fiber.StatusForbidden, label+" is not configured")
		}

		got := presentedKey(ctx, header)

		if subtle.ConstantTimeCompare([]byte(got), []byte(apiKey)) != 1 {
			return fiber.NewError(fiber.StatusUnauthorized, "invalid "+label)
		}

		return ctx.Next()
	}
}
