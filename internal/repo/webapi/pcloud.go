// Package webapi implements external API clients.
package webapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/repo"
)

const (
	// pcloudMaxConcurrent caps how many pCloud API calls run in parallel.
	// pCloud will close connections with EOF when too many arrive at once.
	pcloudMaxConcurrent = 3

	// pcloudMaxRetries is the maximum number of attempts for each API call
	// (including the first).  Retries apply only to transient errors (EOF,
	// auth codes that warrant a re-login).
	pcloudMaxRetries = 3

	// pcloudRetryBase is the initial backoff duration; it doubles each retry.
	pcloudRetryBase = 500 * time.Millisecond

	// pcloudPublicThumbSize is the default geometry requested from getpubthumb.
	// pCloud accepts 16..2048 per side and requires one side to be a multiple
	// of 4; 512x512 comfortably covers the dashboard's album cards.
	pcloudPublicThumbSize = "512x512"

	// pcloudFileLinkTTL bounds how long a cached getfilelink URL is reused.
	// pCloud's signed download URLs are typically valid for several hours; we
	// expire well below that to stay safe and pick up server hostname changes.
	pcloudFileLinkTTL = 50 * time.Minute
)

// isTokenErr returns true when err signals that the pCloud session token
// is no longer valid and a re-login should be attempted.
//
// pCloud closes the TCP connection with EOF when a session token expires
// (instead of returning a JSON error body), so EOF is the primary signal.
// We also catch the JSON auth-error codes for completeness.
func isTokenErr(err error) bool {
	if err == nil {
		return false
	}
	s := err.Error()
	return strings.Contains(s, "EOF") ||
		strings.Contains(s, "API error 1000") || // Log in required
		strings.Contains(s, "API error 2000") || // Log in failed
		strings.Contains(s, "API error 2001") || // Invalid auth token
		strings.Contains(s, "API error 2094") // Invalid access_token
}

// isAuthRejection reports whether err is pCloud refusing the credentials —
// the token errors minus EOF, which is a dropped connection, not a verdict.
func isAuthRejection(err error) bool {
	return isTokenErr(err) && !strings.Contains(err.Error(), "EOF")
}

// pcloudMeta mirrors the JSON structure returned by pCloud's listfolder API.
type pcloudMeta struct {
	Name     string `json:"name"`
	IsFolder bool   `json:"isfolder"`
	FileID   int64  `json:"fileid"`
	// FolderID is pCloud's own id for a folder node. It survives a rename, which
	// is what lets a sync recognize a renamed album folder.
	FolderID int64 `json:"folderid"`
	Size     int64 `json:"size"`
	// Hash is pCloud's hash of the file's content.
	Hash     uint64       `json:"hash"`
	Contents []pcloudMeta `json:"contents"`
}

type pcloudListFolderResponse struct {
	Result   int        `json:"result"`
	Error    string     `json:"error"`
	Metadata pcloudMeta `json:"metadata"`
}

type pcloudFileLinkResponse struct {
	Result int      `json:"result"`
	Error  string   `json:"error"`
	Hosts  []string `json:"hosts"`
	Path   string   `json:"path"`
}

type pcloudPublicLinkResponse struct {
	Result int    `json:"result"`
	Error  string `json:"error"`
	Link   string `json:"link"`
}

type pcloudUserInfoResponse struct {
	Result int    `json:"result"`
	Error  string `json:"error"`
	Auth   string `json:"auth"`
}

// PCloudClient calls the pCloud REST API.
// Auth priority: AccessToken field > Login(username, password).
//
// pCloud uses two different query parameter names depending on how the token was obtained:
//   - OAuth2 token  →  access_token=TOKEN
//   - Session token (from username/password login)  →  auth=TOKEN
//
// fileLinkCacheEntry holds a pCloud getfilelink result with its expiry.
type fileLinkCacheEntry struct {
	url       string
	expiresAt time.Time
}

type PCloudClient struct {
	mu            sync.RWMutex
	token         string // current token value
	tokenParam    string // "auth" for session tokens, "access_token" for OAuth tokens
	oauth         bool   // true when the pre-set token is an OAuth2 access token
	username      string
	password      string
	apiEndpoint   string
	rootFolderIDs []int64 // pCloud folder IDs walked by ListMedia
	httpClient    *http.Client

	// sem limits the number of concurrent pCloud API calls to avoid
	// triggering connection-level rate limiting (EOF responses).
	sem chan struct{}

	// loginMu serializes re-login so that when many goroutines detect a
	// token error at the same time only one issues the userinfo request.
	loginMu sync.Mutex

	// fileLinkCache memoizes getfilelink responses by file_id.
	// pCloud returns expensive temporary URLs that stay valid for hours; this
	// cache prevents N pCloud calls per admin list refresh and benefits Discord
	// embeds when the same image is sent multiple times within the TTL window.
	fileLinkMu    sync.RWMutex
	fileLinkCache map[int64]fileLinkCacheEntry

	// thumbLinkCache memoizes getthumblink responses by file_id, for the same
	// reason and with the same TTL as fileLinkCache: a viewer scrolling a grid
	// asks for the same thumbnails again on every visit.
	thumbLinkMu    sync.RWMutex
	thumbLinkCache map[int64]fileLinkCacheEntry

	// streamClient fetches file bytes for the viewer's media proxy. It has no
	// overall timeout, unlike httpClient: a 200 MB video streamed to a phone
	// legitimately takes minutes, and httpClient's 30s would cut it mid-play.
	streamClient *http.Client
}

// NewPCloudClient creates a new pCloud API client.
//
// If accessToken is non-empty it is used directly and tokenType decides how it
// is sent to pCloud: "oauth" → access_token= (token from a registered pCloud
// OAuth app), anything else → auth= (a session token, e.g. the pcauth cookie).
// When accessToken is empty, call Login(ctx) once at startup to exchange
// username/password for a session token (sent as auth=).
// rootFolderIDs are the pCloud folder IDs ListMedia walks.
func NewPCloudClient(accessToken, tokenType, username, password, apiEndpoint string, rootFolderIDs []int64) *PCloudClient {
	c := &PCloudClient{
		username:       username,
		password:       password,
		apiEndpoint:    strings.TrimSuffix(apiEndpoint, "/"),
		rootFolderIDs:  rootFolderIDs,
		httpClient:     &http.Client{Timeout: 30 * time.Second},
		sem:            make(chan struct{}, pcloudMaxConcurrent),
		fileLinkCache:  make(map[int64]fileLinkCacheEntry),
		thumbLinkCache: make(map[int64]fileLinkCacheEntry),
		streamClient:   newStreamClient(),
	}
	if accessToken != "" {
		c.token = accessToken
		if strings.EqualFold(strings.TrimSpace(tokenType), "oauth") {
			c.tokenParam = "access_token"
			c.oauth = true
		} else {
			c.tokenParam = "auth" // session tokens (pcauth cookie / userinfo getauth) use auth=
		}
	}
	return c
}

// acquire blocks until a slot in the concurrency semaphore is available or
// ctx is canceled.
func (c *PCloudClient) acquire(ctx context.Context) error {
	select {
	case c.sem <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (c *PCloudClient) release() { <-c.sem }

// Login authenticates with username/password and caches the returned session token.
// If a token is already set (from NewPCloudClient) this is a no-op.
// Session tokens are passed to pCloud APIs as the "auth" query parameter.
func (c *PCloudClient) Login(ctx context.Context) error {
	c.mu.RLock()
	hasToken := c.token != ""
	c.mu.RUnlock()
	if hasToken {
		return nil
	}
	return c.doLogin(ctx)
}

// doLogin performs the actual userinfo API call (no token check).
// Retries up to pcloudMaxRetries times on transient errors.
func (c *PCloudClient) doLogin(ctx context.Context) error {
	if c.username == "" || c.password == "" {
		return fmt.Errorf("PCloudClient - Login: no access_token and no username/password configured: %w", repo.ErrSourceAuth)
	}

	apiURL := fmt.Sprintf("%s/userinfo?getauth=1&logout=1&username=%s&password=%s",
		c.apiEndpoint,
		url.QueryEscape(c.username),
		url.QueryEscape(c.password),
	)
	var lastErr error
	backoff := pcloudRetryBase
	for attempt := 1; attempt <= pcloudMaxRetries; attempt++ {
		if attempt > 1 {
			select {
			case <-time.After(backoff):
			case <-ctx.Done():
				return ctx.Err()
			}
			backoff *= 2
		}

		req, err := http.NewRequestWithContext(ctx, http.MethodGet, apiURL, nil)
		if err != nil {
			return fmt.Errorf("PCloudClient - Login - NewRequest: %w", err)
		}

		resp, err := c.httpClient.Do(req)
		if err != nil {
			lastErr = fmt.Errorf("PCloudClient - Login - Do (attempt %d): %w", attempt, err)
			continue
		}

		var result pcloudUserInfoResponse
		decErr := json.NewDecoder(resp.Body).Decode(&result)
		resp.Body.Close()
		if decErr != nil {
			lastErr = fmt.Errorf("PCloudClient - Login - Decode (attempt %d): %w", attempt, decErr)
			continue
		}
		if result.Result != 0 {
			return fmt.Errorf("PCloudClient - Login - API error %d: %s: %w", result.Result, result.Error, repo.ErrSourceAuth)
		}
		if result.Auth == "" {
			return fmt.Errorf("PCloudClient - Login - empty auth token in response")
		}

		c.mu.Lock()
		c.token = result.Auth
		c.tokenParam = "auth" // session tokens use "auth" param, NOT "access_token"
		c.mu.Unlock()
		return nil
	}

	return fmt.Errorf("PCloudClient - Login - all %d attempts failed: %w", pcloudMaxRetries, lastErr)
}

// relogin forces a fresh username/password authentication under the loginMu
// so that concurrent goroutines don't all issue userinfo requests at once.
// If another goroutine already re-logged in while this one was waiting, the
// cached token is used directly without making another API call.
func (c *PCloudClient) relogin(ctx context.Context) error {
	// A token that is still cached was never rejected (a dropped connection
	// leaves it in place), or another goroutine already replaced it.
	c.mu.RLock()
	cached := c.token != ""
	c.mu.RUnlock()

	if cached {
		return nil
	}
	// OAuth access tokens are permanent (until revoked) and have no
	// username/password refresh path. Falling back to username/password here
	// would both be wrong and surface a misleading verification-code error, so
	// fail clearly instead.
	if c.oauth {
		return fmt.Errorf("PCloudClient - relogin: OAuth access token rejected (revoked or wrong region); re-authorize the pCloud app for a new PCLOUD_ACCESS_TOKEN: %w", repo.ErrSourceAuth)
	}
	if c.username == "" {
		return fmt.Errorf("PCloudClient - relogin: no username/password configured for token refresh: %w", repo.ErrSourceAuth)
	}

	c.loginMu.Lock()
	defer c.loginMu.Unlock()

	// If another goroutine finished re-login while we waited, reuse its token.
	c.mu.RLock()
	hasToken := c.token != ""
	c.mu.RUnlock()
	if hasToken {
		return nil
	}

	return c.doLogin(ctx)
}

// authQuery returns the correct query parameter for the current token type.
func (c *PCloudClient) authQuery() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.tokenParam + "=" + url.QueryEscape(c.token)
}

// clearToken drops the cached token so the next relogin fetches a fresh one.
func (c *PCloudClient) clearToken() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.token = ""
	c.tokenParam = ""
}

// retryWithRelogin runs call under the shared pCloud retry policy: up to
// pcloudMaxRetries attempts with exponential backoff, re-logging in between
// attempts. Token errors are the only retriable class, so reaching attempt > 1
// always means the cached token was rejected; anything else returns immediately.
// It is a free function because Go methods cannot have type parameters.
func retryWithRelogin[T any](
	ctx context.Context,
	c *PCloudClient,
	op string,
	call func(context.Context) (T, error),
) (T, error) {
	var zero T
	var lastErr error
	backoff := pcloudRetryBase

	for attempt := 1; attempt <= pcloudMaxRetries; attempt++ {
		if attempt > 1 {
			select {
			case <-time.After(backoff):
			case <-ctx.Done():
				return zero, ctx.Err()
			}
			backoff *= 2

			if c.username != "" {
				if rerr := c.relogin(ctx); rerr != nil {
					return zero, fmt.Errorf("PCloudClient - %s - relogin: %w", op, rerr)
				}
			}
		}

		out, err := call(ctx)
		if err == nil {
			return out, nil
		}
		lastErr = err

		if !isTokenErr(err) {
			return zero, err // non-retriable
		}
		// Only a rejection says anything about the token; a dropped connection
		// (EOF) keeps it and simply retries. And only a token that can be
		// fetched again may be dropped: an OAuth or preset session token with
		// no username behind it would otherwise be gone until a restart.
		if isAuthRejection(err) && c.oauth {
			// A refused OAuth token stays refused; retrying only delays the news.
			return zero, fmt.Errorf("PCloudClient - %s: OAuth access token rejected (revoked or wrong region); re-authorize the pCloud app for a new PCLOUD_ACCESS_TOKEN: %w: %w", op, repo.ErrSourceAuth, err)
		}

		if isAuthRejection(err) && c.username != "" {
			c.clearToken() // next attempt re-logs in
		}
	}

	if isAuthRejection(lastErr) {
		return zero, fmt.Errorf("PCloudClient - %s - all %d attempts failed: %w: %w", op, pcloudMaxRetries, repo.ErrSourceAuth, lastErr)
	}

	return zero, fmt.Errorf("PCloudClient - %s - all %d attempts failed: %w", op, pcloudMaxRetries, lastErr)
}

// ---------------------------------------------------------------------------
// ListMedia
// ---------------------------------------------------------------------------

// ListMedia recursively lists all media files under every configured root
// folder. Each returned MediaEntry carries the immediate parent folder name
// (album name). Files directly inside a root (no album subfolder) are skipped.
func (c *PCloudClient) ListMedia(ctx context.Context) ([]repo.MediaEntry, error) {
	var entries []repo.MediaEntry
	for _, folderID := range c.rootFolderIDs {
		folderEntries, err := c.listFolder(ctx, folderID)
		if err != nil {
			return nil, fmt.Errorf("PCloudClient - ListMedia - folderID=%d: %w", folderID, err)
		}
		entries = append(entries, folderEntries...)
	}
	return entries, nil
}

// listFolder recursively lists all media files under folderID.
// Retries up to pcloudMaxRetries times; re-logs in if the token has expired.
func (c *PCloudClient) listFolder(ctx context.Context, folderID int64) ([]repo.MediaEntry, error) {
	return retryWithRelogin(ctx, c, "ListFolder", func(ctx context.Context) ([]repo.MediaEntry, error) {
		return c.doListFolder(ctx, folderID)
	})
}

func (c *PCloudClient) doListFolder(ctx context.Context, folderID int64) ([]repo.MediaEntry, error) {
	if err := c.acquire(ctx); err != nil {
		return nil, err
	}
	defer c.release()

	apiURL := fmt.Sprintf("%s/listfolder?folderid=%d&recursive=1&%s",
		c.apiEndpoint, folderID, c.authQuery())

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, apiURL, nil)
	if err != nil {
		return nil, fmt.Errorf("PCloudClient - ListFolder - NewRequest: %w", err)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("PCloudClient - ListFolder - Do: %w", err)
	}
	defer resp.Body.Close()

	var result pcloudListFolderResponse
	if err = json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("PCloudClient - ListFolder - Decode: %w", err)
	}
	if result.Result != 0 {
		return nil, fmt.Errorf("PCloudClient - ListFolder - API error %d: %s", result.Result, result.Error)
	}

	// The root's own name heads every path below, so a filter can name a subtree
	// ("Crawler") whether that folder is itself a configured root or sits inside
	// one. pCloud omits the name for the account root, which then contributes
	// nothing and leaves paths starting at the album's own top-level folder.
	rootName := strings.TrimSpace(result.Metadata.Name)

	var entries []repo.MediaEntry
	for _, child := range result.Metadata.Contents {
		if !child.IsFolder {
			continue
		}
		collectMedia(child, child.Name, child.FolderID, joinFolderPath(rootName, child.Name), &entries)
	}
	return entries, nil
}

// joinFolderPath appends a folder name to a path, tolerating an empty parent.
func joinFolderPath(parent, name string) string {
	if parent == "" {
		return name
	}
	return parent + "/" + name
}

// collectMedia recursively walks a pCloud folder tree node, collecting image and
// video files (per mediaExtensions). Unknown extensions and root-level files are
// skipped. albumName, albumFolderID and albumPath always describe the leaf
// folder holding the file: the id lets a sync follow the folder across a rename,
// the path lets a delivery rule address a whole subtree at once.
func collectMedia(node pcloudMeta, albumName string, albumFolderID int64, albumPath string, out *[]repo.MediaEntry) {
	for _, child := range node.Contents {
		if child.IsFolder {
			collectMedia(child, child.Name, child.FolderID, joinFolderPath(albumPath, child.Name), out)
			continue
		}
		kind, ok := entity.KindOfExtension(child.Name)
		if !ok {
			kind = entity.MediaKindFile // the sync keeps it only if it is a sidecar
		}
		*out = append(*out, repo.MediaEntry{
			FileID:           child.FileID,
			Name:             child.Name,
			ParentFolderName: albumName,
			ParentFolderID:   albumFolderID,
			ParentPath:       albumPath,
			Kind:             kind,
			Size:             child.Size,
			Version:          strconv.FormatUint(child.Hash, 10),
		})
	}
}

// ---------------------------------------------------------------------------
// ResolveDownloadURL
// ---------------------------------------------------------------------------

// getFileLinkFromCache returns a cached download URL when present and unexpired.
func (c *PCloudClient) getFileLinkFromCache(fileID int64) (string, bool) {
	c.fileLinkMu.RLock()
	defer c.fileLinkMu.RUnlock()
	entry, ok := c.fileLinkCache[fileID]
	if !ok || time.Now().After(entry.expiresAt) {
		return "", false
	}
	return entry.url, true
}

// putFileLinkInCache stores a freshly resolved URL with TTL.
func (c *PCloudClient) putFileLinkInCache(fileID int64, url string) {
	c.fileLinkMu.Lock()
	defer c.fileLinkMu.Unlock()
	c.fileLinkCache[fileID] = fileLinkCacheEntry{
		url:       url,
		expiresAt: time.Now().Add(pcloudFileLinkTTL),
	}
}

// ResolveDownloadURL returns a temporary download URL for a pCloud file.
// Retries up to pcloudMaxRetries times; re-logs in if the token has expired.
// Results are cached in memory for pcloudFileLinkTTL to avoid repeating the
// API call for the same file_id (e.g. admin list refreshes).
func (c *PCloudClient) ResolveDownloadURL(ctx context.Context, m entity.Image) (string, error) {
	if url, ok := c.getFileLinkFromCache(m.FileID); ok {
		return url, nil
	}

	link, err := retryWithRelogin(ctx, c, "ResolveDownloadURL", func(ctx context.Context) (string, error) {
		return c.doGetFileLink(ctx, m.FileID)
	})
	if err != nil {
		return "", err
	}

	c.putFileLinkInCache(m.FileID, link)

	return link, nil
}

func (c *PCloudClient) doGetFileLink(ctx context.Context, fileID int64) (string, error) {
	if err := c.acquire(ctx); err != nil {
		return "", err
	}
	defer c.release()

	apiURL := fmt.Sprintf("%s/getfilelink?fileid=%d&forcedownload=0&%s",
		c.apiEndpoint, fileID, c.authQuery())

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, apiURL, nil)
	if err != nil {
		return "", fmt.Errorf("PCloudClient - GetFileLink - NewRequest: %w", err)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("PCloudClient - GetFileLink - Do: %w", err)
	}
	defer resp.Body.Close()

	var result pcloudFileLinkResponse
	if err = json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return "", fmt.Errorf("PCloudClient - GetFileLink - Decode: %w", err)
	}
	if result.Result != 0 {
		return "", fmt.Errorf("PCloudClient - GetFileLink - API error %d: %s", result.Result, result.Error)
	}
	if len(result.Hosts) == 0 {
		return "", fmt.Errorf("PCloudClient - GetFileLink - no hosts returned")
	}
	return "https://" + result.Hosts[0] + result.Path, nil
}

// ---------------------------------------------------------------------------
// ResolveShareURL
// ---------------------------------------------------------------------------

// ResolveShareURL returns a permanent public share URL for a pCloud file
// (getfilepublink). Unlike ResolveDownloadURL the URL is not bound to the
// caller's IP and never expires, so the caller persists it instead of relying
// on the in-memory TTL cache. getfilepublink is idempotent: if a public link
// already exists for the file, the existing one is returned.
// Retries up to pcloudMaxRetries times; re-logs in if the token has expired.
func (c *PCloudClient) ResolveShareURL(ctx context.Context, m entity.Image) (string, error) {
	return retryWithRelogin(ctx, c, "ResolveShareURL", func(ctx context.Context) (string, error) {
		return c.doGetFilePublicLink(ctx, m.FileID)
	})
}

func (c *PCloudClient) doGetFilePublicLink(ctx context.Context, fileID int64) (string, error) {
	if err := c.acquire(ctx); err != nil {
		return "", err
	}
	defer c.release()

	apiURL := fmt.Sprintf("%s/getfilepublink?fileid=%d&%s",
		c.apiEndpoint, fileID, c.authQuery())

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, apiURL, nil)
	if err != nil {
		return "", fmt.Errorf("PCloudClient - GetFilePublicLink - NewRequest: %w", err)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("PCloudClient - GetFilePublicLink - Do: %w", err)
	}
	defer resp.Body.Close()

	var result pcloudPublicLinkResponse
	if err = json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return "", fmt.Errorf("PCloudClient - GetFilePublicLink - Decode: %w", err)
	}
	if result.Result != 0 {
		return "", fmt.Errorf("PCloudClient - GetFilePublicLink - API error %d: %s", result.Result, result.Error)
	}
	if result.Link == "" {
		return "", fmt.Errorf("PCloudClient - GetFilePublicLink - no link returned")
	}
	return result.Link, nil
}

// ---------------------------------------------------------------------------
// ThumbURL
// ---------------------------------------------------------------------------

// ThumbURL builds a direct getpubthumb URL from a public share link.
//
// The link ResolveShareURL returns (https://u.pcloud.link/publink/show?code=XZ…)
// is a *landing page*, not the file — dropping it into an <img> tag renders
// nothing. getpubthumb serves the thumbnail bytes for the same share code,
// needs no auth token and is not bound to the caller's IP, which makes it the
// only form a browser on the viewer's machine can actually load.
//
// size is a "WxH" geometry; empty means pcloudPublicThumbSize. Returns "" when
// shareURL carries no code parameter, leaving the fallback to the caller.
func (c *PCloudClient) ThumbURL(shareURL string, m entity.Image, size string) string {
	code := publicLinkCode(shareURL)
	if code == "" {
		return ""
	}
	if strings.TrimSpace(size) == "" {
		size = pcloudPublicThumbSize
	}
	return fmt.Sprintf("%s/getpubthumb?code=%s&fileid=%d&size=%s",
		c.apiEndpoint, url.QueryEscape(code), m.FileID, url.QueryEscape(size))
}

// publicLinkCode extracts the share code from a pCloud public link.
func publicLinkCode(publicLink string) string {
	parsed, err := url.Parse(strings.TrimSpace(publicLink))
	if err != nil {
		return ""
	}
	return parsed.Query().Get("code")
}
