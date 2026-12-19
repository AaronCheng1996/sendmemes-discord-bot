package extpages

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/AaronCheng1996/sendmemes-discord-bot/config"
	"github.com/AaronCheng1996/sendmemes-discord-bot/pkg/logger"
	"github.com/gofiber/fiber/v2"
)

// seen is what the page's service was asked.
type seen struct {
	path, query, prefix, cookie, adminKey, auth, body string
}

func setup(t *testing.T, adminKey string, upstream http.HandlerFunc) (*fiber.App, *Pages) {
	t.Helper()

	return setupPage(t, adminKey, "", upstream)
}

// setupPage is setup with the page's own key, which may be "".
func setupPage(t *testing.T, adminKey, pageKey string, upstream http.HandlerFunc) (*fiber.App, *Pages) {
	t.Helper()

	srv := httptest.NewServer(upstream)
	t.Cleanup(srv.Close)

	var pages config.ExtPages
	if err := pages.UnmarshalText([]byte(`[{"name":"curator","title":"Curator","url":"` + srv.URL + `/base","key":"` + pageKey + `"}]`)); err != nil {
		t.Fatal(err)
	}

	p := New(pages, adminKey, logger.New("error"))
	app := fiber.New()
	p.AdminRoutes(app.Group("/v1/admin"))
	p.Routes(app.Group("/v1"))

	return app, p
}

// answer is one response, read whole.
type answer struct {
	status  int
	header  http.Header
	cookies []*http.Cookie
	body    string
}

func do(t *testing.T, app *fiber.App, req *http.Request) answer {
	t.Helper()

	resp, err := app.Test(req, -1)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()

	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}

	return answer{status: resp.StatusCode, header: resp.Header, cookies: resp.Cookies(), body: string(b)}
}

func get(target string) *http.Request {
	return httptest.NewRequest(http.MethodGet, target, http.NoBody)
}

// open asks for a ticket and redeems it, as the dashboard's frame does, and
// returns the session cookie.
func open(t *testing.T, app *fiber.App) *http.Cookie {
	t.Helper()

	resp := do(t, app, httptest.NewRequest(http.MethodPost, "/v1/admin/ext/curator/ticket", http.NoBody))

	var got struct {
		URL string `json:"url"`
	}
	if err := json.Unmarshal([]byte(resp.body), &got); err != nil {
		t.Fatal(err)
	}

	if !strings.HasPrefix(got.URL, "/v1/ext/curator/?sm_ticket=") {
		t.Fatalf("ticket url %q", got.URL)
	}

	resp = do(t, app, get(got.URL+"&tab=2"))
	if resp.status != http.StatusSeeOther {
		t.Fatalf("redeem: %d", resp.status)
	}

	if loc := resp.header.Get("Location"); loc != "/v1/ext/curator/?tab=2" {
		t.Errorf("redeem sends the browser to %q, want the same address without the ticket", loc)
	}

	for _, c := range resp.cookies {
		if strings.HasPrefix(c.Name, "sm_ext_") {
			if c.Path != "/v1/ext/curator/" || !c.HttpOnly || c.SameSite != http.SameSiteStrictMode {
				t.Errorf("cookie %+v", c)
			}

			return c
		}
	}

	t.Fatal("no session cookie")

	return nil
}

func TestPagePassesOnWithoutTheBotsCredentials(t *testing.T) {
	t.Parallel()

	var got seen

	app, _ := setup(t, "admin-secret", func(w http.ResponseWriter, r *http.Request) {
		b, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}

		got = seen{
			path: r.URL.Path, query: r.URL.RawQuery, prefix: r.Header.Get("X-Forwarded-Prefix"),
			cookie: r.Header.Get("Cookie"), adminKey: r.Header.Get("X-Admin-Key"), auth: r.Header.Get("Authorization"),
			body: string(b),
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Add("Set-Cookie", "a=1; Path=/")
		w.Header().Add("Set-Cookie", "b=2; Path=/")
		w.WriteHeader(http.StatusCreated)

		if _, err := io.WriteString(w, `{"ok":true}`); err != nil {
			t.Error(err)
		}
	})

	session := open(t, app)

	req := httptest.NewRequest(http.MethodPost, "/v1/ext/curator/api/groups/7?x=1&y=%20", strings.NewReader(`{"keep":[1,2]}`))
	req.AddCookie(session)
	req.AddCookie(&http.Cookie{Name: "theirs", Value: "v"})
	req.Header.Set("X-Admin-Key", "admin-secret")
	req.Header.Set("Authorization", "Bearer admin-secret")

	resp := do(t, app, req)
	if resp.status != http.StatusCreated || resp.body != `{"ok":true}` || resp.header.Get("Content-Type") != "application/json" {
		t.Fatalf("answer %d %q %q", resp.status, resp.body, resp.header.Get("Content-Type"))
	}

	if n := len(resp.header.Values("Set-Cookie")); n != 2 {
		t.Errorf("%d Set-Cookie headers came back, want both", n)
	}

	want := seen{path: "/base/api/groups/7", query: "x=1&y=%20", prefix: "/v1/ext/curator", cookie: "theirs=v", body: `{"keep":[1,2]}`}
	if got != want {
		t.Errorf("the service saw\n %+v\nwant\n %+v", got, want)
	}
}

// A page's key goes to its service in place of whatever the browser sent,
// and the dashboard's list never shows it.
func TestPageKeyGoesToTheServiceOnly(t *testing.T) {
	t.Parallel()

	var auth string

	app, _ := setupPage(t, "admin-secret", "page-secret", func(w http.ResponseWriter, r *http.Request) {
		auth = r.Header.Get("Authorization")

		w.WriteHeader(http.StatusNoContent)
	})

	req := get("/v1/ext/curator/api/albums")
	req.AddCookie(open(t, app))
	req.Header.Set("Authorization", "Bearer from-the-browser")

	if resp := do(t, app, req); resp.status != http.StatusNoContent {
		t.Fatalf("answer %d", resp.status)
	}

	if auth != "Bearer page-secret" {
		t.Errorf("the service saw Authorization %q", auth)
	}

	if list := do(t, app, get("/v1/admin/ext")); strings.Contains(list.body, "page-secret") {
		t.Errorf("the list shows the key: %s", list.body)
	}
}

func TestPageRefusesWithoutAValidSession(t *testing.T) {
	t.Parallel()

	calls := 0
	app, p := setup(t, "admin-secret", func(http.ResponseWriter, *http.Request) { calls++ })

	// No cookie at all, a frame's navigation: a short page saying why.
	req := get("/v1/ext/curator/")
	req.Header.Set("Sec-Fetch-Dest", "iframe")

	resp := do(t, app, req)
	if resp.status != http.StatusUnauthorized || !strings.HasPrefix(resp.header.Get("Content-Type"), "text/html") {
		t.Errorf("no cookie: %d %s", resp.status, resp.header.Get("Content-Type"))
	}

	// A forged ticket.
	if resp := do(t, app, get("/v1/ext/curator/?sm_ticket=9999999999.AAAA")); resp.status != http.StatusUnauthorized {
		t.Errorf("forged ticket: %d", resp.status)
	}

	// A session that has run out.
	session := open(t, app)
	p.now = func() time.Time { return time.Now().Add(sessionTTL + time.Minute) }

	req = get("/v1/ext/curator/")
	req.AddCookie(session)

	if resp := do(t, app, req); resp.status != http.StatusUnauthorized {
		t.Errorf("expired session: %d", resp.status)
	}

	// Another instance's cookie (a different admin key) under the same name
	// is not this one's.
	other, _ := setup(t, "another-key", func(http.ResponseWriter, *http.Request) { calls++ })
	p.now = time.Now

	req = get("/v1/ext/curator/")
	req.AddCookie(&http.Cookie{Name: p.cookie, Value: session.Value})

	if resp := do(t, other, req); resp.status != http.StatusUnauthorized {
		t.Errorf("another instance's session: %d", resp.status)
	}

	if calls != 0 {
		t.Errorf("the service was asked %d times", calls)
	}
}

func TestPageWithoutAdminKeyNeverOpens(t *testing.T) {
	t.Parallel()

	app, _ := setup(t, "", func(http.ResponseWriter, *http.Request) { t.Error("the service was asked") })

	if resp := do(t, app, get("/v1/ext/curator/")); resp.status != http.StatusForbidden {
		t.Errorf("%d", resp.status)
	}
}

func TestPagePathsStayInsideThePage(t *testing.T) {
	t.Parallel()

	var path string

	app, _ := setup(t, "k", func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		switch r.URL.Path {
		case "/base/go-home":
			http.Redirect(w, r, "/base/home?n=1", http.StatusFound)
		case "/base/go-out":
			http.Redirect(w, r, "https://example.com/x", http.StatusFound)
		case "/base/go-next":
			// Raw: http.Redirect would make it an absolute path itself.
			w.Header().Set("Location", "next")
			w.WriteHeader(http.StatusFound)
		}
	})
	session := open(t, app)

	visit := func(target string) answer {
		req := get(target)
		req.AddCookie(session)

		return do(t, app, req)
	}

	// No trailing slash: relative links would resolve one level up.
	if resp := visit("/v1/ext/curator?a=b"); resp.status != http.StatusPermanentRedirect || resp.header.Get("Location") != "/v1/ext/curator/?a=b" {
		t.Errorf("bare page: %d %q", resp.status, resp.header.Get("Location"))
	}

	visit("/v1/ext/curator/a/../b/")

	if path != "/base/b/" {
		t.Errorf("dot segments reached %q", path)
	}

	for target, want := range map[string]string{
		"/v1/ext/curator/go-home": "/v1/ext/curator/home?n=1",
		"/v1/ext/curator/go-out":  "https://example.com/x",
		"/v1/ext/curator/go-next": "next",
	} {
		if loc := visit(target).header.Get("Location"); loc != want {
			t.Errorf("%s redirects to %q, want %q", target, loc, want)
		}
	}
}

func TestPageList(t *testing.T) {
	t.Parallel()

	app, _ := setup(t, "k", func(http.ResponseWriter, *http.Request) {})

	resp := do(t, app, get("/v1/admin/ext"))
	if want := `{"pages":[{"name":"curator","title":"Curator","path":"/v1/ext/curator/"}]}`; resp.body != want {
		t.Errorf("%s", resp.body)
	}

	if resp := do(t, app, httptest.NewRequest(http.MethodPost, "/v1/admin/ext/nope/ticket", http.NoBody)); resp.status != http.StatusNotFound {
		t.Errorf("ticket for an unknown page: %d", resp.status)
	}
}

func TestLocationKeepsAServiceThatKnowsItsPrefix(t *testing.T) {
	t.Parallel()

	base, err := url.Parse("http://curator:8080/base")
	if err != nil {
		t.Fatal(err)
	}

	p := &Pages{}
	pg := page{name: "curator", base: base}

	for loc, want := range map[string]string{
		"/v1/ext/curator/x":            "/v1/ext/curator/x",
		"http://curator:8080/base/y":   "/v1/ext/curator/y",
		"http://curator:8080/base/y#f": "/v1/ext/curator/y#f",
		"//elsewhere/z":                "//elsewhere/z",
	} {
		if got := p.location(pg, loc); got != want {
			t.Errorf("%s: %q, want %q", loc, got, want)
		}
	}
}
