package httpsource_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/repo"
	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/repo/httpsource"
	"github.com/stretchr/testify/require"
)

const (
	pageOne = `{
		"files": [
			{"path": "Media/Cats/cat1.jpg", "url": "/files/cat1.jpg", "size": 10, "version": "v1",
			 "thumb_url": "/thumbs/cat1.jpg"},
			{"path": "Media/Cats/notes.txt", "url": "files/notes.txt"},
			{"path": "Media/loose.jpg", "url": "/files/loose.jpg"},
			{"path": "Media/Cats/nourl.jpg"},
			{"path": "Media/Cats/cat1.jpg", "url": "/files/duplicate.jpg"}
		],
		"next": "index?page=2"
	}`
	pageTwo = `{
		"files": [
			{"path": "/Media//Dogs/./dog.mp4", "url": "https://cdn.example.com/dog.mp4",
			 "share_url": "https://share.example.com/dog", "id": "f-9", "folder_id": "d-1"}
		]
	}`
)

// library serves a two-page index, guarded by a token, and the files
// themselves, open to anyone.
func library(t *testing.T) *httptest.Server {
	t.Helper()

	mux := http.NewServeMux()
	mux.HandleFunc("/lib/index", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer secret" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}

		body := pageOne
		if r.URL.Query().Get("page") == "2" {
			body = pageTwo
		}

		w.Header().Set("Content-Type", "application/json")

		if _, err := io.WriteString(w, body); err != nil {
			t.Error(err)
		}
	})
	mux.HandleFunc("/files/", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			t.Error("the index token was sent with a file request")
		}

		w.Header().Set("Content-Type", "application/octet-stream")
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader([]byte("0123456789")))
	})
	mux.HandleFunc("/thumbs/", func(w http.ResponseWriter, _ *http.Request) {
		if _, err := io.WriteString(w, "small"); err != nil {
			t.Error(err)
		}
	})

	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	return srv
}

func TestListMedia(t *testing.T) {
	t.Parallel()

	srv := library(t)
	s := httpsource.New(srv.URL+"/lib/index", "secret")

	entries, err := s.ListMedia(context.Background())
	require.NoError(t, err)
	require.Len(t, entries, 3, "a root-level file, a file with no URL and a duplicate are left out")

	cat, notes, dog := entries[0], entries[1], entries[2]

	require.Equal(t, "cat1.jpg", cat.Name)
	require.Equal(t, "Cats", cat.ParentFolderName)
	require.Equal(t, "Media/Cats", cat.ParentPath)
	require.Equal(t, entity.MediaKindImage, cat.Kind)
	require.Equal(t, int64(10), cat.Size)
	require.Equal(t, "v1", cat.Version)
	require.Positive(t, cat.FileID)

	require.Equal(t, entity.MediaKindFile, notes.Kind)
	require.Equal(t, cat.ParentFolderID, notes.ParentFolderID, "one folder, one id")

	require.Equal(t, "dog.mp4", dog.Name)
	require.Equal(t, "Media/Dogs", dog.ParentPath, "empty and dot segments are dropped")
	require.Equal(t, entity.MediaKindVideo, dog.Kind)

	// An id given by the index survives a move; a path is the id otherwise.
	again := httpsource.New(srv.URL+"/lib/index", "secret")
	entries2, err := again.ListMedia(context.Background())
	require.NoError(t, err)
	require.Equal(t, entries, entries2, "ids are stable from one listing to the next")
}

func TestListMediaFailsLoudly(t *testing.T) {
	t.Parallel()

	srv := library(t)

	_, err := httpsource.New(srv.URL+"/lib/index", "wrong").ListMedia(context.Background())
	require.ErrorContains(t, err, "HTTP 401")

	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if _, werr := io.WriteString(w, "<html>"); werr != nil {
			t.Error(werr)
		}
	}))
	t.Cleanup(bad.Close)

	_, err = httpsource.New(bad.URL, "").ListMedia(context.Background())
	require.ErrorContains(t, err, "not JSON")
}

func TestURLs(t *testing.T) {
	t.Parallel()

	srv := library(t)
	s := httpsource.New(srv.URL+"/lib/index", "secret")
	ctx := context.Background()

	entries, err := s.ListMedia(ctx)
	require.NoError(t, err)

	cat := entity.Image{FileID: entries[0].FileID, URL: "cat1.jpg", Source: entity.MediaSourceHTTP}
	notes := entity.Image{FileID: entries[1].FileID, URL: "notes.txt"}
	dog := entity.Image{FileID: entries[2].FileID, URL: "dog.mp4"}

	u, err := s.ResolveDownloadURL(ctx, cat)
	require.NoError(t, err)
	require.Equal(t, srv.URL+"/files/cat1.jpg", u, "a URL is read against its page")

	u, err = s.ResolveDownloadURL(ctx, notes)
	require.NoError(t, err)
	require.Equal(t, srv.URL+"/lib/files/notes.txt", u, "a relative URL without a slash is relative to the page's folder")

	share, err := s.ResolveShareURL(ctx, dog)
	require.NoError(t, err)
	require.Equal(t, "https://share.example.com/dog", share)
	require.Equal(t, share, s.ThumbURL(share, dog, ""), "with no thumb_url the original is its own thumbnail")

	share, err = s.ResolveShareURL(ctx, cat)
	require.NoError(t, err)
	require.Equal(t, srv.URL+"/files/cat1.jpg", share, "the share URL defaults to the URL")
	require.Equal(t, srv.URL+"/thumbs/cat1.jpg", s.ThumbURL(share, cat, ""))

	_, err = s.ResolveDownloadURL(ctx, entity.Image{FileID: 42, URL: "gone.jpg"})
	require.True(t, errors.Is(err, httpsource.ErrNotIndexed), "got %v", err)
}

func TestURLsBeforeTheFirstListing(t *testing.T) {
	t.Parallel()

	srv := library(t)

	entries, err := httpsource.New(srv.URL+"/lib/index", "secret").ListMedia(context.Background())
	require.NoError(t, err)

	// A fresh source, as after a restart, reads the index on demand.
	u, err := httpsource.New(srv.URL+"/lib/index", "secret").ResolveDownloadURL(context.Background(),
		entity.Image{FileID: entries[0].FileID, URL: "cat1.jpg"})
	require.NoError(t, err)
	require.Equal(t, srv.URL+"/files/cat1.jpg", u)
}

func TestOpenMedia(t *testing.T) {
	t.Parallel()

	srv := library(t)
	s := httpsource.New(srv.URL+"/lib/index", "secret")
	ctx := context.Background()

	entries, err := s.ListMedia(ctx)
	require.NoError(t, err)

	cat := entity.Image{FileID: entries[0].FileID, URL: "cat1.jpg"}

	whole, err := s.OpenMedia(ctx, cat, entity.MediaVariantOriginal, "")
	require.NoError(t, err)
	require.Equal(t, "0123456789", read(t, whole))
	require.Equal(t, "image/jpeg", whole.ContentType, "octet-stream gives way to the extension's type")
	require.True(t, whole.Ranged)
	require.False(t, whole.Partial)

	part, err := s.OpenMedia(ctx, cat, entity.MediaVariantOriginal, "bytes=2-4")
	require.NoError(t, err)
	require.Equal(t, "234", read(t, part))
	require.True(t, part.Partial)
	require.Equal(t, "bytes 2-4/10", part.ContentRange)

	_, err = s.OpenMedia(ctx, cat, entity.MediaVariantOriginal, "bytes=50-60")
	require.True(t, errors.Is(err, repo.ErrUnsatisfiableRange), "got %v", err)

	thumb, err := s.OpenMedia(ctx, cat, entity.MediaVariantThumb, "bytes=0-1")
	require.NoError(t, err)
	require.Equal(t, "small", read(t, thumb), "the thumbnail is fetched whole")
	require.False(t, thumb.Ranged)
}

func read(t *testing.T, s repo.MediaStream) string {
	t.Helper()

	defer s.Body.Close()

	var sb strings.Builder

	_, err := io.Copy(&sb, s.Body)
	require.NoError(t, err)

	return sb.String()
}
