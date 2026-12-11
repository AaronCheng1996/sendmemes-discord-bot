package webapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/repo"
)

// pcloudViewerThumbSize is the geometry the viewer's grids ask getthumblink
// for. 512 covers a three-column phone grid at 3x density with room to spare;
// crop=0 keeps the aspect ratio, so this is a bounding box, not a square.
const pcloudViewerThumbSize = "512x512"

// pcloudStreamHeaderTimeout bounds the wait for a content server to start
// answering. Only the headers are bounded; the body may take as long as the
// phone needs to drain it.
const pcloudStreamHeaderTimeout = 30 * time.Second

func newStreamClient() *http.Client {
	t, ok := http.DefaultTransport.(*http.Transport)
	if !ok {
		return &http.Client{}
	}
	t = t.Clone()
	t.ResponseHeaderTimeout = pcloudStreamHeaderTimeout
	return &http.Client{Transport: t}
}

// OpenMedia streams m from pCloud for the viewer's media proxy.
//
// The bytes have to travel through this server: getfilelink and getthumblink
// both mint URLs bound to the IP that asked for them, so the phone could not
// use them even if it were handed one. Originals honor byteRange (pCloud's
// content servers support ranges, which is what lets a video seek); thumbnails
// are small and always sent whole.
//
// ctx must outlive the read of the returned Body, since it governs the
// underlying request.
func (c *PCloudClient) OpenMedia(ctx context.Context, m entity.Image, variant entity.MediaVariant, byteRange string) (repo.MediaStream, error) {
	if variant == entity.MediaVariantThumb {
		link, err := c.resolveThumbLink(ctx, m.FileID)
		if err != nil {
			return repo.MediaStream{}, err
		}
		stream, err := c.fetchStream(ctx, link, "")
		if err != nil {
			c.dropThumbLink(m.FileID)
			return repo.MediaStream{}, err
		}
		stream.Ranged = false
		return stream, nil
	}

	stream, err := c.openOriginal(ctx, m, byteRange)
	if err == nil || errors.Is(err, repo.ErrUnsatisfiableRange) {
		return stream, err
	}
	// A cached link may have expired or moved hosts before its TTL ran out;
	// mint a fresh one once before giving up.
	c.dropFileLink(m.FileID)
	return c.openOriginal(ctx, m, byteRange)
}

func (c *PCloudClient) openOriginal(ctx context.Context, m entity.Image, byteRange string) (repo.MediaStream, error) {
	link, err := c.ResolveDownloadURL(ctx, m)
	if err != nil {
		return repo.MediaStream{}, err
	}
	stream, err := c.fetchStream(ctx, link, byteRange)
	if err != nil {
		return repo.MediaStream{}, err
	}
	// Content servers answer octet-stream for some files; the extension is
	// what the browser needs to decide between <img> and <video> decoding.
	if ct := entity.ContentTypeOf(m.URL); ct != "application/octet-stream" {
		stream.ContentType = ct
	}
	stream.Ranged = true
	return stream, nil
}

// fetchStream GETs link (forwarding byteRange) and hands back the open body.
func (c *PCloudClient) fetchStream(ctx context.Context, link, byteRange string) (repo.MediaStream, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, link, http.NoBody)
	if err != nil {
		return repo.MediaStream{}, fmt.Errorf("PCloudClient - OpenMedia - NewRequest: %w", err)
	}
	if byteRange != "" {
		req.Header.Set("Range", byteRange)
	}

	resp, err := c.streamClient.Do(req)
	if err != nil {
		return repo.MediaStream{}, fmt.Errorf("PCloudClient - OpenMedia - Do: %w", err)
	}

	switch resp.StatusCode {
	case http.StatusOK, http.StatusPartialContent:
		return repo.MediaStream{
			Body:          resp.Body,
			ContentType:   resp.Header.Get("Content-Type"),
			ContentLength: resp.ContentLength,
			Partial:       resp.StatusCode == http.StatusPartialContent,
			ContentRange:  resp.Header.Get("Content-Range"),
		}, nil
	case http.StatusRequestedRangeNotSatisfiable:
		resp.Body.Close()
		return repo.MediaStream{}, fmt.Errorf("PCloudClient - OpenMedia: %w", repo.ErrUnsatisfiableRange)
	default:
		resp.Body.Close()
		return repo.MediaStream{}, fmt.Errorf("PCloudClient - OpenMedia - content server answered %d", resp.StatusCode)
	}
}

// resolveThumbLink returns a getthumblink URL for fileID, cached like
// getfilelink results are.
func (c *PCloudClient) resolveThumbLink(ctx context.Context, fileID int64) (string, error) {
	c.thumbLinkMu.RLock()
	entry, ok := c.thumbLinkCache[fileID]
	c.thumbLinkMu.RUnlock()
	if ok && time.Now().Before(entry.expiresAt) {
		return entry.url, nil
	}

	link, err := retryWithRelogin(ctx, c, "ResolveThumbLink", func(ctx context.Context) (string, error) {
		return c.doGetThumbLink(ctx, fileID)
	})
	if err != nil {
		return "", err
	}

	c.thumbLinkMu.Lock()
	c.thumbLinkCache[fileID] = fileLinkCacheEntry{url: link, expiresAt: time.Now().Add(pcloudFileLinkTTL)}
	c.thumbLinkMu.Unlock()

	return link, nil
}

func (c *PCloudClient) doGetThumbLink(ctx context.Context, fileID int64) (string, error) {
	if err := c.acquire(ctx); err != nil {
		return "", err
	}
	defer c.release()

	apiURL := fmt.Sprintf("%s/getthumblink?fileid=%d&size=%s&crop=0&%s",
		c.apiEndpoint, fileID, pcloudViewerThumbSize, c.authQuery())

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, apiURL, http.NoBody)
	if err != nil {
		return "", fmt.Errorf("PCloudClient - GetThumbLink - NewRequest: %w", err)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("PCloudClient - GetThumbLink - Do: %w", err)
	}
	defer resp.Body.Close()

	var result pcloudFileLinkResponse // getthumblink answers in getfilelink's shape
	if err = json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&result); err != nil {
		return "", fmt.Errorf("PCloudClient - GetThumbLink - Decode: %w", err)
	}
	if result.Result != 0 {
		return "", fmt.Errorf("PCloudClient - GetThumbLink - API error %d: %s", result.Result, result.Error)
	}
	if len(result.Hosts) == 0 {
		return "", fmt.Errorf("PCloudClient - GetThumbLink - no hosts returned")
	}
	return "https://" + result.Hosts[0] + result.Path, nil
}

func (c *PCloudClient) dropFileLink(fileID int64) {
	c.fileLinkMu.Lock()
	delete(c.fileLinkCache, fileID)
	c.fileLinkMu.Unlock()
}

func (c *PCloudClient) dropThumbLink(fileID int64) {
	c.thumbLinkMu.Lock()
	delete(c.thumbLinkCache, fileID)
	c.thumbLinkMu.Unlock()
}
