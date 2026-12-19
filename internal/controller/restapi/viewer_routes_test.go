package restapi

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/AaronCheng1996/sendmemes-discord-bot/config"
	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/repo"
	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/usecase"
	"github.com/AaronCheng1996/sendmemes-discord-bot/pkg/logger"
	"github.com/gofiber/fiber/v2"
	"github.com/stretchr/testify/require"
)

// fakeViewer accepts exactly one signature and serves one file.
type fakeViewer struct{}

func (fakeViewer) ListAlbums(context.Context, entity.ViewerAlbumQuery, int, int) ([]entity.ViewerAlbum, int, error) {
	return []entity.ViewerAlbum{
		{Album: entity.Album{ID: 1, Name: "A"}, CoverImageID: 9},
		{Album: entity.Album{ID: 2, Name: "B", SendConfigJSON: `{"nsfw": true, "caption": "x"}`}},
		{Album: entity.Album{ID: 3, Name: "C", SendConfigJSON: `{"nsfw": "broken"}`}},
	}, 3, nil
}

func (fakeViewer) GetAlbum(context.Context, int) (entity.ViewerAlbum, []entity.Image, error) {
	return entity.ViewerAlbum{}, nil, entity.ErrViewerNotFound
}

func (fakeViewer) RandomAlbum(context.Context) (entity.Album, error) { return entity.Album{ID: 1}, nil }

func (fakeViewer) Feed(context.Context, int) ([]entity.Image, error) { return nil, nil }

func (fakeViewer) LikeAlbum(context.Context, int) error { return nil }

func (fakeViewer) SignMedia(int, entity.MediaVariant) (int64, string) { return 99, "good" }

func (fakeViewer) VerifyMedia(_ int, _ entity.MediaVariant, exp int64, sig string) bool {
	return exp == 99 && sig == "good"
}

func (fakeViewer) OpenMedia(_ context.Context, _ int, _ entity.MediaVariant, byteRange string) (repo.MediaStream, error) {
	if byteRange != "" {
		return repo.MediaStream{
			Body: io.NopCloser(strings.NewReader("12")), ContentType: "video/mp4",
			ContentLength: 2, Partial: true, ContentRange: "bytes 0-1/10", Ranged: true,
		}, nil
	}
	return repo.MediaStream{Body: io.NopCloser(strings.NewReader("bytes")), ContentType: "image/png", ContentLength: 5}, nil
}

// AlbumFile knows album 1's album.json, a file with a space in its name,
// and a file whose content is not kept.
func (fakeViewer) AlbumFile(_ context.Context, albumID int, name string) (entity.AlbumFile, error) {
	text := `{"display":"reader"}`
	notes := "chapter notes"

	switch {
	case albumID != 1:
		return entity.AlbumFile{}, entity.ErrViewerNotFound
	case name == "album.json":
		return entity.AlbumFile{Name: name, Content: &text}, nil
	case name == "Ch1 - notes.txt":
		return entity.AlbumFile{Name: name, Content: &notes}, nil
	case name == "big.txt":
		return entity.AlbumFile{Name: name, Error: "too large"}, nil
	}

	return entity.AlbumFile{}, entity.ErrViewerNotFound
}

// rawPack is the ten-byte archive fakeViewer streams.
const rawPack = "cg.data.cgz"

// OpenAlbumFile has album 1's rawPack, which answers a range, and its
// page.html.
func (fakeViewer) OpenAlbumFile(_ context.Context, albumID int, name, byteRange string) (repo.MediaStream, error) {
	switch {
	case albumID != 1:
		return repo.MediaStream{}, entity.ErrViewerNotFound
	case name == rawPack && byteRange == "bytes=99-":
		return repo.MediaStream{}, repo.ErrUnsatisfiableRange
	case name == rawPack && byteRange != "":
		return repo.MediaStream{
			Body: io.NopCloser(strings.NewReader("234")), ContentType: "text/html",
			ContentLength: 3, Partial: true, ContentRange: "bytes 2-4/10", Ranged: true,
		}, nil
	case name == rawPack:
		return repo.MediaStream{Body: io.NopCloser(strings.NewReader("0123456789")), ContentLength: 10, Ranged: true}, nil
	case name == "page.html":
		return repo.MediaStream{Body: io.NopCloser(strings.NewReader("<p>")), ContentType: "text/html", ContentLength: 3}, nil
	}

	return repo.MediaStream{}, entity.ErrViewerNotFound
}

// fakeAnnotations has one file waiting for every kind.
type fakeAnnotations struct{ usecase.Annotations }

func (fakeAnnotations) Pending(_ context.Context, kind, _ string, _ int) ([]entity.PendingAnnotation, int, error) {
	return []entity.PendingAnnotation{{ImageID: 7, Name: kind + ".png"}}, 1, nil
}

func (fakeAnnotations) ForAlbum(context.Context, int, string) ([]entity.Annotation, error) {
	return []entity.Annotation{{ImageID: 7, Kind: "tags", Data: []byte(`{"tags":["cat"]}`)}}, nil
}

// fakeSettings supplies the ingest key NewRouter resolves per request.
type fakeSettings struct{ usecase.AppSettings }

func (fakeSettings) GetIngestAPIKey(context.Context) (string, error) { return "ingest-key", nil }

// fakeAPIKeys knows one live key per scope and one revoked key.
type fakeAPIKeys struct{ usecase.APIKeys }

func (fakeAPIKeys) Authenticate(_ context.Context, secret string) (entity.APIKey, bool, error) {
	switch secret {
	case "runs-key":
		return entity.APIKey{ID: 1, Name: "crawler", Scopes: []entity.APIScope{entity.ScopeRunsWrite}}, true, nil
	case "ocr-key":
		return entity.APIKey{ID: 2, Name: "ocr", Scopes: []entity.APIScope{entity.ScopeImageTextWork}}, true, nil
	case "events-key":
		return entity.APIKey{ID: 3, Name: "plugin", Scopes: []entity.APIScope{entity.ScopeEventsRead}}, true, nil
	case "tags-key":
		return entity.APIKey{ID: 4, Name: "tagger", Scopes: []entity.APIScope{entity.ScopeAnnotationsWork}}, true, nil
	default: // unknown or revoked: the use case reports both as not found
		return entity.APIKey{}, false, nil
	}
}

// fakeEvents serves a feed that filters by type, as the real one does.
type fakeEvents struct{ usecase.Events }

func (fakeEvents) Feed(_ context.Context, _ int64, types []entity.EventType, _ int) ([]entity.Event, int64, error) {
	all := []entity.Event{{ID: 8, Type: entity.EventAlbumCreated}, {ID: 9, Type: entity.EventAlertRaised}}

	out := []entity.Event{}
	for _, e := range all {
		w := entity.Webhook{EventTypes: types}
		if w.Wants(e.Type) {
			out = append(out, e)
		}
	}

	return out, 9, nil
}

// fakeImageText answers the three routes the key tests below call.
type fakeImageText struct{ usecase.ImageText }

func (fakeImageText) Search(_ context.Context, q string, _, _ int) ([]entity.ImageTextHit, int, error) {
	return []entity.ImageTextHit{{ImageID: 7, AlbumID: 1, Text: q}}, 1, nil
}

func (fakeImageText) Pending(context.Context, int) ([]entity.PendingImageText, int, error) {
	return []entity.PendingImageText{{ImageID: 7, Name: "a.png"}}, 1, nil
}

func (fakeImageText) Status(context.Context) (entity.ImageTextStatus, error) {
	return entity.ImageTextStatus{Images: 1}, nil
}

func viewerTestApp(t *testing.T) *fiber.App {
	t.Helper()
	app := fiber.New()
	cfg := &config.Config{}
	cfg.Admin.APIKey = "admin-key"
	cfg.Viewer.APIKey = "viewer-key"
	cfg.Metrics.Enabled = false
	NewRouter(app, cfg, &Deps{
		Viewer: fakeViewer{}, Settings: fakeSettings{}, ImageText: fakeImageText{}, APIKeys: fakeAPIKeys{}, Events: fakeEvents{},
		Annotations: fakeAnnotations{},
	}, logger.New("error"))
	return app
}

// result is what a test needs from a response, read and closed up front.
type result struct {
	status int
	header http.Header
	body   string
}

func do(t *testing.T, app *fiber.App, req *http.Request) result {
	t.Helper()

	resp, err := app.Test(req)
	require.NoError(t, err)

	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)

	return result{status: resp.StatusCode, header: resp.Header, body: string(body)}
}

// The viewer key alone must be enough for the viewer, and no other key may
// stand in for it.
func TestViewerRoutesNeedOnlyTheViewerKey(t *testing.T) {
	t.Parallel()
	app := viewerTestApp(t)

	req := httptest.NewRequest(http.MethodGet, "/v1/viewer/albums", http.NoBody)
	req.Header.Set("X-Viewer-Key", "viewer-key")
	res := do(t, app, req)
	require.Equal(t, http.StatusOK, res.status, res.body)
	require.Contains(t, res.body, `"cover_url":"/v1/viewer/media/9/thumb?exp=99`) // JSON escapes the &

	for _, key := range []string{"", "admin-key", "ingest-key"} {
		req := httptest.NewRequest(http.MethodGet, "/v1/viewer/albums", http.NoBody)
		req.Header.Set("X-Viewer-Key", key)
		require.Equal(t, http.StatusUnauthorized, do(t, app, req).status, "key %q", key)
	}
}

// Every album says whether it is NSFW, and one whose config cannot be read
// says yes. Nothing else of the send config gets out.
func TestViewerAlbumsCarryNSFW(t *testing.T) {
	t.Parallel()

	req := httptest.NewRequest(http.MethodGet, "/v1/viewer/albums", http.NoBody)
	req.Header.Set("X-Viewer-Key", "viewer-key")
	res := do(t, viewerTestApp(t), req)

	var page struct {
		Items []struct {
			ID   int   `json:"id"`
			NSFW *bool `json:"nsfw"`
		} `json:"items"`
	}
	require.NoError(t, json.Unmarshal([]byte(res.body), &page))

	got := map[int]bool{}
	for _, a := range page.Items {
		require.NotNil(t, a.NSFW, "album %d", a.ID)
		got[a.ID] = *a.NSFW
	}
	require.Equal(t, map[int]bool{1: false, 2: true, 3: true}, got)
	require.NotContains(t, res.body, "caption")
}

// Media URLs authorize themselves; no header is involved.
func TestViewerMediaIsSignedNotKeyed(t *testing.T) {
	t.Parallel()
	app := viewerTestApp(t)

	get := func(url string) result {
		return do(t, app, httptest.NewRequest(http.MethodGet, url, http.NoBody))
	}

	res := get("/v1/viewer/media/9/thumb?exp=99&sig=good")
	require.Equal(t, http.StatusOK, res.status)
	require.Equal(t, "bytes", res.body)
	require.Equal(t, "image/png", res.header.Get("Content-Type"))
	require.Empty(t, res.header.Get("Accept-Ranges"))

	require.Equal(t, http.StatusForbidden, get("/v1/viewer/media/9/thumb?exp=99&sig=bad").status)
	require.Equal(t, http.StatusForbidden, get("/v1/viewer/media/9/thumb?exp=soon&sig=good").status)
	require.Equal(t, http.StatusNotFound, get("/v1/viewer/media/9/huge?exp=99&sig=good").status)

	req := httptest.NewRequest(http.MethodGet, "/v1/viewer/media/9/original?exp=99&sig=good", http.NoBody)
	req.Header.Set("Range", "bytes=0-1")
	res = do(t, app, req)
	require.Equal(t, http.StatusPartialContent, res.status)
	require.Equal(t, "12", res.body)
	require.Equal(t, "bytes 0-1/10", res.header.Get("Content-Range"))
	require.Equal(t, "bytes", res.header.Get("Accept-Ranges"))
}

// The admin and ingest groups must be unaffected by the viewer's arrival.
func TestOtherGroupsStillGuarded(t *testing.T) {
	t.Parallel()
	app := viewerTestApp(t)

	req := httptest.NewRequest(http.MethodPost, "/v1/runs", http.NoBody)
	req.Header.Set("X-Viewer-Key", "viewer-key")
	require.Equal(t, http.StatusUnauthorized, do(t, app, req).status)

	req = httptest.NewRequest(http.MethodGet, "/v1/admin/albums", http.NoBody)
	req.Header.Set("X-Viewer-Key", "viewer-key")
	require.Equal(t, http.StatusUnauthorized, do(t, app, req).status)
}

// The three image-text audiences each get their own key and nobody else's:
// the viewer searches, the OCR sidecar works the queue, the dashboard watches.
func TestImageTextRoutesEachNeedTheirOwnKey(t *testing.T) {
	t.Parallel()
	app := viewerTestApp(t)

	cases := []struct {
		path, header, key string
	}{
		{"/v1/viewer/search?q=hi", "X-Viewer-Key", "viewer-key"},
		{"/v1/image-text/pending", "X-Ingest-Key", "ingest-key"},
		{"/v1/admin/image-text/status", "X-Admin-Key", "admin-key"},
	}
	keys := []string{"viewer-key", "ingest-key", "admin-key"}

	for _, c := range cases {
		req := httptest.NewRequest(http.MethodGet, c.path, http.NoBody)
		req.Header.Set(c.header, c.key)
		res := do(t, app, req)
		require.Equal(t, http.StatusOK, res.status, "%s: %s", c.path, res.body)

		for _, other := range keys {
			if other == c.key {
				continue
			}

			req := httptest.NewRequest(http.MethodGet, c.path, http.NoBody)
			req.Header.Set(c.header, other)
			require.Equal(t, http.StatusUnauthorized, do(t, app, req).status, "%s with %s", c.path, other)
		}
	}
}

// A sidecar file is served as JSON or plain text by its decoded name, never
// sniffed; one that is unknown or has no kept content is a 404.
func TestViewerAlbumFiles(t *testing.T) {
	t.Parallel()
	app := viewerTestApp(t)

	get := func(path string) result {
		req := httptest.NewRequest(http.MethodGet, path, http.NoBody)
		req.Header.Set("X-Viewer-Key", "viewer-key")
		return do(t, app, req)
	}

	res := get("/v1/viewer/albums/1/files/album.json")
	require.Equal(t, http.StatusOK, res.status, res.body)
	require.Equal(t, `{"display":"reader"}`, res.body)
	require.Contains(t, res.header.Get("Content-Type"), "application/json")
	require.Equal(t, "nosniff", res.header.Get("X-Content-Type-Options"))

	res = get("/v1/viewer/albums/1/files/Ch1%20-%20notes.txt")
	require.Equal(t, http.StatusOK, res.status, res.body)
	require.Equal(t, "chapter notes", res.body)
	require.Contains(t, res.header.Get("Content-Type"), "text/plain")

	for _, path := range []string{
		"/v1/viewer/albums/1/files/big.txt",
		"/v1/viewer/albums/1/files/nope.json",
		"/v1/viewer/albums/2/files/album.json",
	} {
		require.Equal(t, http.StatusNotFound, get(path).status, path)
	}
}

// A sidecar file's bytes stream from the source with the range passed on, as
// a type its name decides rather than whatever the source called it.
func TestViewerAlbumFileRaw(t *testing.T) {
	t.Parallel()
	app := viewerTestApp(t)

	get := func(path, byteRange string) result {
		req := httptest.NewRequest(http.MethodGet, path, http.NoBody)
		req.Header.Set("X-Viewer-Key", "viewer-key")

		if byteRange != "" {
			req.Header.Set("Range", byteRange)
		}

		return do(t, app, req)
	}

	res := get("/v1/viewer/albums/1/files/cg.data.cgz/raw", "")
	require.Equal(t, http.StatusOK, res.status, res.body)
	require.Equal(t, "0123456789", res.body)
	require.Equal(t, "application/octet-stream", res.header.Get("Content-Type"))
	require.Equal(t, "bytes", res.header.Get("Accept-Ranges"))
	require.Equal(t, "nosniff", res.header.Get("X-Content-Type-Options"))

	res = get("/v1/viewer/albums/1/files/cg.data.cgz/raw", "bytes=2-4")
	require.Equal(t, http.StatusPartialContent, res.status, res.body)
	require.Equal(t, "234", res.body)
	require.Equal(t, "bytes 2-4/10", res.header.Get("Content-Range"))
	require.Equal(t, "application/octet-stream", res.header.Get("Content-Type"))

	require.Equal(t, http.StatusRequestedRangeNotSatisfiable, get("/v1/viewer/albums/1/files/cg.data.cgz/raw", "bytes=99-").status)

	res = get("/v1/viewer/albums/1/files/page.html/raw", "")
	require.Equal(t, http.StatusOK, res.status, res.body)
	require.Equal(t, "application/octet-stream", res.header.Get("Content-Type"))
	require.Empty(t, res.header.Get("Accept-Ranges"))

	for _, path := range []string{
		"/v1/viewer/albums/1/files/nope.cgz/raw",
		"/v1/viewer/albums/2/files/cg.data.cgz/raw",
	} {
		require.Equal(t, http.StatusNotFound, get(path, "").status, path)
	}

	req := httptest.NewRequest(http.MethodGet, "/v1/viewer/albums/1/files/cg.data.cgz/raw", http.NoBody)
	require.Equal(t, http.StatusUnauthorized, do(t, app, req).status)
}
