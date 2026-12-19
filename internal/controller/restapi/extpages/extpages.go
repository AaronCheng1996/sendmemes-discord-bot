// Package extpages serves pages of other services inside the dashboard.
//
// Each page in EXT_PAGES is reached at /v1/ext/<name>/ and passed on to its
// service, so it needs no port or public address of its own. The dashboard
// keeps the admin key in session storage and sends it as a header, which a
// frame's navigation cannot carry. So the dashboard asks for a ticket
// behind the admin key, the frame opens /v1/ext/<name>/?sm_ticket=…, and the
// bot trades the ticket for a cookie scoped to that page's path. Every
// request under the path must carry the cookie, and is passed on without
// it and without any of the bot's keys.
//
// A page runs on the dashboard's origin, so it is trusted the way the
// dashboard is: list only services you run yourself.
package extpages

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"html"
	"net"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/AaronCheng1996/sendmemes-discord-bot/config"
	"github.com/AaronCheng1996/sendmemes-discord-bot/pkg/logger"
	"github.com/gofiber/fiber/v2"
)

// Prefix is where the pages are served.
const Prefix = "/v1/ext/"

const (
	dialTimeout   = 10 * time.Second
	headerTimeout = 2 * time.Minute
	idleConns     = 8
	idleTimeout   = 90 * time.Second

	// ticketTTL is how long a ticket from the dashboard opens its page: only
	// the moment between asking for it and the frame loading.
	ticketTTL = time.Minute
	// sessionTTL is how long the cookie a ticket buys lasts.
	sessionTTL = 12 * time.Hour
)

// ticketParam carries a ticket; named so no page's own parameter is taken
// for one.
const ticketParam = "sm_ticket"

// withheld reports the request headers a page's service never sees: the
// bot's own credentials, which the page has no use for, and what the proxy
// sets itself.
func withheld(key string) bool {
	switch key {
	case "X-Admin-Key", "X-Api-Key", "X-Ingest-Key", "X-Viewer-Key", "Authorization",
		"Host", "Content-Length", "Cookie":
		return true
	}

	return hopByHop(key)
}

// hopByHop reports the headers that describe one connection, not the message.
func hopByHop(key string) bool {
	switch key {
	case "Connection", "Keep-Alive", "Proxy-Authenticate", "Proxy-Authorization",
		"Proxy-Connection", "Te", "Trailer", "Transfer-Encoding", "Upgrade":
		return true
	}

	return false
}

type page struct {
	name  string
	title string
	base  *url.URL
	auth  string // "Bearer <key>", or empty
}

// Pages serves the configured pages.
type Pages struct {
	pages  map[string]page
	order  []string
	secret []byte // nil without an admin key: then nothing opens
	cookie string
	client *http.Client
	now    func() time.Time
	l      logger.Interface
}

// New prepares the pages. Tickets and cookies are signed with a key derived
// from the admin key, so rotating it ends every open session.
func New(cfg config.ExtPages, adminKey string, l logger.Interface) *Pages {
	p := &Pages{
		pages: map[string]page{},
		now:   time.Now,
		l:     l,
		client: &http.Client{
			// A redirect is the page's to make, so it goes back to the browser.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
			Transport: &http.Transport{
				Proxy:                 nil,
				DialContext:           (&net.Dialer{Timeout: dialTimeout}).DialContext,
				ResponseHeaderTimeout: headerTimeout,
				MaxIdleConnsPerHost:   idleConns,
				IdleConnTimeout:       idleTimeout,
				// The browser's Accept-Encoding is passed on, so the body
				// comes back as the browser asked for it.
				DisableCompression: true,
			},
		},
	}

	for _, c := range cfg {
		base, err := url.Parse(c.URL)
		if err != nil { // config.ExtPages has checked it already
			continue
		}

		base.Path = strings.TrimRight(base.Path, "/")

		pg := page{name: c.Name, title: c.Title, base: base}
		if c.Key != "" {
			pg.auth = "Bearer " + c.Key
		}

		p.pages[c.Name] = pg
		p.order = append(p.order, c.Name)
	}

	if adminKey != "" {
		p.secret = mac([]byte(adminKey), "sendmemes ext pages")
		// Cookies do not tell ports apart, and two bot instances may share a
		// host name: the name differs per instance so neither overwrites the
		// other's.
		p.cookie = "sm_ext_" + hex.EncodeToString(mac(p.secret, "cookie"))[:8]
	}

	return p
}

// Enabled reports whether any page is configured.
func (p *Pages) Enabled() bool { return len(p.order) > 0 }

// AdminRoutes lists the pages and hands out tickets, on the admin group.
// The list is there even when empty, so the dashboard can tell "no pages"
// from a bot that predates them.
func (p *Pages) AdminRoutes(admin fiber.Router) {
	admin.Get("/ext", p.list)
	admin.Post("/ext/:name/ticket", p.ticket)
}

// Routes serves the pages themselves, on the /v1 group.
func (p *Pages) Routes(v1 fiber.Router) {
	if !p.Enabled() {
		return
	}

	v1.All("/ext/:name", p.serve)
	v1.All("/ext/:name/*", p.serve)
}

type listedPage struct {
	Name  string `json:"name"`
	Title string `json:"title"`
	Path  string `json:"path"`
}

func (p *Pages) list(ctx *fiber.Ctx) error {
	out := make([]listedPage, 0, len(p.order))
	for _, name := range p.order {
		pg := p.pages[name]
		out = append(out, listedPage{Name: pg.name, Title: pg.title, Path: Prefix + pg.name + "/"})
	}

	return ctx.JSON(fiber.Map{"pages": out})
}

func (p *Pages) ticket(ctx *fiber.Ctx) error {
	name := ctx.Params("name")
	if _, ok := p.pages[name]; !ok {
		return ctx.Status(http.StatusNotFound).JSON(fiber.Map{"error": "no such page"})
	}

	t := p.sign("ticket", name, p.now().Add(ticketTTL))

	return ctx.JSON(fiber.Map{
		"url":        Prefix + name + "/?" + ticketParam + "=" + url.QueryEscape(t),
		"expires_in": int(ticketTTL.Seconds()),
	})
}

func (p *Pages) serve(ctx *fiber.Ctx) error {
	name := ctx.Params("name")

	pg, ok := p.pages[name]
	if !ok {
		return ctx.Status(http.StatusNotFound).SendString("no such page")
	}

	// The cleaned, decoded path: a "/../" can neither leave the page nor
	// reach above its service's base path.
	clean := string(ctx.Request().URI().Path())
	root := Prefix + name

	if clean == root {
		// Relative links inside the page need the trailing slash.
		return ctx.Redirect(root+"/"+query(ctx, ""), http.StatusPermanentRedirect)
	}

	rest, ok := strings.CutPrefix(clean, root+"/")
	if !ok {
		return ctx.Status(http.StatusBadRequest).SendString("bad page path")
	}

	if p.secret == nil {
		return p.denied(ctx, http.StatusForbidden, "The admin key is not configured, so no page can open.")
	}

	if t := ctx.Query(ticketParam); t != "" {
		return p.redeem(ctx, name, t)
	}

	if !p.verify("session", name, ctx.Cookies(p.cookie)) {
		return p.denied(ctx, http.StatusUnauthorized, "This page's session has ended. Open it again from the dashboard.")
	}

	return p.forward(ctx, pg, rest)
}

// redeem trades a ticket for the page's cookie and sends the browser back
// to the same address without the ticket, so it stays out of history and
// out of anything the page passes on.
func (p *Pages) redeem(ctx *fiber.Ctx, name, ticket string) error {
	if !p.verify("ticket", name, ticket) {
		return p.denied(ctx, http.StatusUnauthorized, "This link has expired. Open the page again from the dashboard.")
	}

	ctx.Cookie(&fiber.Cookie{
		Name:     p.cookie,
		Value:    p.sign("session", name, p.now().Add(sessionTTL)),
		Path:     Prefix + name + "/",
		MaxAge:   int(sessionTTL.Seconds()),
		Secure:   ctx.Protocol() == "https",
		HTTPOnly: true,
		SameSite: fiber.CookieSameSiteStrictMode,
	})
	ctx.Set(fiber.HeaderCacheControl, "no-store")
	ctx.Set(fiber.HeaderReferrerPolicy, "no-referrer")

	return ctx.Redirect(string(ctx.Request().URI().PathOriginal())+query(ctx, ticketParam), http.StatusSeeOther)
}

// query is the request's query string with one parameter left out, "?"
// included when anything is left.
func query(ctx *fiber.Ctx, drop string) string {
	args := &orderedArgs{}

	ctx.Request().URI().QueryArgs().VisitAll(func(k, v []byte) {
		if string(k) != drop {
			args.add(string(k), string(v))
		}
	})

	if s := args.encode(); s != "" {
		return "?" + s
	}

	return ""
}

// orderedArgs keeps the parameters in order, which url.Values does not.
type orderedArgs struct{ kv [][2]string }

func (a *orderedArgs) add(k, v string) { a.kv = append(a.kv, [2]string{k, v}) }

func (a *orderedArgs) encode() string {
	parts := make([]string, 0, len(a.kv))
	for _, kv := range a.kv {
		parts = append(parts, url.QueryEscape(kv[0])+"="+url.QueryEscape(kv[1]))
	}

	return strings.Join(parts, "&")
}

func (p *Pages) forward(ctx *fiber.Ctx, pg page, rest string) error {
	target := *pg.base
	target.Path = path.Join(pg.base.Path, "/"+rest)

	if strings.HasSuffix(rest, "/") || rest == "" {
		target.Path = strings.TrimRight(target.Path, "/") + "/"
	}

	target.RawPath = ""
	target.RawQuery = string(ctx.Request().URI().QueryString())

	// The body as it came, still encoded (ctx.Body decodes it), and copied:
	// fasthttp may reuse its buffer while the answer is still streaming.
	body := bytes.Clone(ctx.Request().Body())

	req, err := http.NewRequestWithContext(ctx.UserContext(), ctx.Method(), target.String(), bytes.NewReader(body))
	if err != nil {
		return ctx.Status(http.StatusBadRequest).SendString("bad request")
	}

	req.ContentLength = int64(len(body))
	p.copyRequestHeaders(ctx, req, pg)

	resp, err := p.client.Do(req) //nolint:bodyclose // fasthttp closes it once sent, below
	if err != nil {
		p.l.Warn("extpages - %s: %v", pg.name, err)

		return p.denied(ctx, http.StatusBadGateway, "The page's service did not answer.")
	}

	ctx.Response().Header.SetNoDefaultContentType(true)
	ctx.Status(resp.StatusCode)

	for k, vs := range resp.Header {
		if hopByHop(k) {
			continue
		}

		for _, v := range vs {
			if k == fiber.HeaderLocation {
				v = p.location(pg, v)
			}

			ctx.Response().Header.Add(k, v)
		}
	}

	size := -1
	if resp.ContentLength >= 0 {
		size = int(resp.ContentLength)
	}

	// Streamed, not read whole: a page may serve large files. fasthttp
	// closes the body once it is sent, or when the browser goes away.
	ctx.Response().SetBodyStream(resp.Body, size)

	return nil
}

func (p *Pages) copyRequestHeaders(ctx *fiber.Ctx, req *http.Request, pg page) {
	ctx.Request().Header.VisitAll(func(k, v []byte) {
		key := http.CanonicalHeaderKey(string(k))
		if withheld(key) {
			return
		}

		req.Header.Add(key, string(v))
	})

	// The page's own cookies go on; the bot's session cookie does not.
	var kept []string

	ctx.Request().Header.VisitAllCookie(func(k, v []byte) {
		if string(k) != p.cookie {
			kept = append(kept, string(k)+"="+string(v))
		}
	})

	if len(kept) > 0 {
		req.Header.Set("Cookie", strings.Join(kept, "; "))
	}

	// The browser's Authorization was withheld above; this one is the
	// bot's word to the service that the request came through it.
	if pg.auth != "" {
		req.Header.Set("Authorization", pg.auth)
	}

	req.Header.Set("X-Forwarded-Prefix", Prefix+pg.name)
	req.Header.Set("X-Forwarded-Proto", ctx.Protocol())
	req.Header.Set("X-Forwarded-Host", ctx.Hostname())

	if prior := ctx.Get(fiber.HeaderXForwardedFor); prior != "" {
		req.Header.Set(fiber.HeaderXForwardedFor, prior+", "+ctx.IP())
	} else {
		req.Header.Set(fiber.HeaderXForwardedFor, ctx.IP())
	}
}

// location keeps a redirect inside the page: an absolute path, or the
// service's own address, is put back under the page's prefix.
func (p *Pages) location(pg page, loc string) string {
	u, err := url.Parse(loc)
	if err != nil || !ownAddress(pg, loc, u) {
		return loc
	}

	root := Prefix + pg.name
	if strings.HasPrefix(u.Path, root+"/") || u.Path == root {
		return u.RequestURI() // the service knew its prefix
	}

	rest := strings.TrimPrefix(u.Path, pg.base.Path)
	if !strings.HasPrefix(rest, "/") {
		rest = "/" + rest
	}

	out := root + rest
	if u.RawQuery != "" {
		out += "?" + u.RawQuery
	}

	if u.Fragment != "" {
		out += "#" + u.Fragment
	}

	return out
}

// ownAddress reports a redirect to the service itself: an absolute path, or
// a URL with the service's own scheme and host. Anything relative resolves
// under the page already, and anything else is somewhere else entirely.
func ownAddress(pg page, loc string, u *url.URL) bool {
	if u.IsAbs() {
		return u.Scheme == pg.base.Scheme && u.Host == pg.base.Host
	}

	return strings.HasPrefix(loc, "/") && !strings.HasPrefix(loc, "//")
}

// denied answers a refused request: a short page for a frame or a tab, a
// line of text for anything else.
func (p *Pages) denied(ctx *fiber.Ctx, status int, msg string) error {
	ctx.Set(fiber.HeaderCacheControl, "no-store")

	dest := ctx.Get("Sec-Fetch-Dest")
	if dest == "iframe" || dest == "document" || (dest == "" && ctx.Accepts("text/html") == "text/html") {
		ctx.Set(fiber.HeaderContentType, fiber.MIMETextHTMLCharsetUTF8)

		return ctx.Status(status).SendString(`<!doctype html><meta charset="utf-8"><meta name="color-scheme" content="light dark">` +
			`<body style="font:14px system-ui,sans-serif;margin:2rem"><p>` + html.EscapeString(msg) + `</p></body>`)
	}

	return ctx.Status(status).SendString(msg)
}

func mac(key []byte, parts ...string) []byte {
	h := hmac.New(sha256.New, key)
	h.Write([]byte(strings.Join(parts, "\x00")))

	return h.Sum(nil)
}

// sign makes a token that says kind for page name until exp.
func (p *Pages) sign(kind, name string, exp time.Time) string {
	e := strconv.FormatInt(exp.Unix(), 10)

	return e + "." + base64.RawURLEncoding.EncodeToString(mac(p.secret, kind, name, e))
}

func (p *Pages) verify(kind, name, token string) bool {
	if p.secret == nil || token == "" {
		return false
	}

	e, sig, ok := strings.Cut(token, ".")
	if !ok {
		return false
	}

	exp, err := strconv.ParseInt(e, 10, 64)
	if err != nil || !p.now().Before(time.Unix(exp, 0)) {
		return false
	}

	got, err := base64.RawURLEncoding.DecodeString(sig)
	if err != nil {
		return false
	}

	return hmac.Equal(got, mac(p.secret, kind, name, e))
}
