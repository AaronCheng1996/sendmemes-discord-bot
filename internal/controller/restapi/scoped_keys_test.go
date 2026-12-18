package restapi

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

// A per-client key opens the routes of its scope and no others: a known key
// without the scope is refused with 403, an unknown one with 401. The single
// ingest key still opens everything it always did, under any of the headers
// a client may send it in.
func TestScopedKeys(t *testing.T) {
	t.Parallel()
	app := viewerTestApp(t)

	cases := []struct {
		name, path, header, key string
		want                    int
	}{
		{"pending with the ocr key", "/v1/image-text/pending", "X-API-Key", "ocr-key", http.StatusOK},
		{"pending with the runs key", "/v1/image-text/pending", "X-API-Key", "runs-key", http.StatusForbidden},
		{"pending with an unknown key", "/v1/image-text/pending", "X-API-Key", "nope", http.StatusUnauthorized},
		{"pending with no key", "/v1/image-text/pending", "", "", http.StatusUnauthorized},
		{"pending with the ingest key as X-API-Key", "/v1/image-text/pending", "X-API-Key", "ingest-key", http.StatusOK},
		{"pending with the ocr key as X-Ingest-Key", "/v1/image-text/pending", "X-Ingest-Key", "ocr-key", http.StatusOK},
		{"pending with the ocr key as Bearer", "/v1/image-text/pending", "Authorization", "Bearer ocr-key", http.StatusOK},
		{"pending with the viewer key", "/v1/image-text/pending", "X-API-Key", "viewer-key", http.StatusUnauthorized},
	}

	for _, c := range cases {
		req := httptest.NewRequest(http.MethodGet, c.path, http.NoBody)
		if c.header != "" {
			req.Header.Set(c.header, c.key)
		}

		res := do(t, app, req)
		require.Equal(t, c.want, res.status, "%s: %s", c.name, res.body)
	}
}

// The runs routes take the runs scope: the ocr key is known but not allowed.
// (The handler itself needs a body and a use case, so only the guard's
// answers are checked here.)
func TestRunsNeedTheRunsScope(t *testing.T) {
	t.Parallel()
	app := viewerTestApp(t)

	req := httptest.NewRequest(http.MethodPost, "/v1/runs", http.NoBody)
	req.Header.Set("X-API-Key", "ocr-key")
	require.Equal(t, http.StatusForbidden, do(t, app, req).status)

	req = httptest.NewRequest(http.MethodPatch, "/v1/runs/1", http.NoBody)
	req.Header.Set("X-API-Key", "nope")
	require.Equal(t, http.StatusUnauthorized, do(t, app, req).status)
}

// A guard on one route must not reach the routes beside it: the viewer and
// the admin API answer to their own keys only, whatever was registered last.
func TestScopeGuardsStayOnTheirRoutes(t *testing.T) {
	t.Parallel()
	app := viewerTestApp(t)

	req := httptest.NewRequest(http.MethodGet, "/v1/viewer/albums", http.NoBody)
	req.Header.Set("X-Viewer-Key", "viewer-key")
	require.Equal(t, http.StatusOK, do(t, app, req).status)

	req = httptest.NewRequest(http.MethodGet, "/v1/admin/albums", http.NoBody)
	req.Header.Set("X-API-Key", "runs-key")
	require.Equal(t, http.StatusUnauthorized, do(t, app, req).status)
}
