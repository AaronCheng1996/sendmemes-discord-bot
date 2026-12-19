// Package httpsource implements a MediaSource read from an index served over
// HTTP: a JSON list of files, each with the path that places it in an album
// and the URL its bytes are fetched from. Anything that can produce that list
// can be a library: a static file next to a CDN, a script over S3, a small
// service in front of a NAS.
package httpsource

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/repo"
)

const (
	// indexTimeout bounds reading one page of the index.
	indexTimeout = 2 * time.Minute
	// maxIndexBytes bounds one page of the index: room for a few hundred
	// thousand files.
	maxIndexBytes = 128 << 20
	// maxPages bounds how many "next" links are followed in one listing.
	maxPages = 1000
	// streamHeaderTimeout bounds the wait for a file server to start
	// answering a stream; the body may take as long as the reader needs.
	streamHeaderTimeout = 30 * time.Second
)

// ErrNotIndexed is returned for a file the latest index does not list.
var ErrNotIndexed = errors.New("the file is not in the library index")

// IndexFile is one file of the index.
type IndexFile struct {
	// Path places the file: the root's name, the folders, the file name
	// ("Media/Cats/cat1.jpg"). The folder holding the file is its album.
	Path string `json:"path"`
	// URL is where the bytes are fetched from, absolute or relative to the
	// page of the index that lists it. It must work without credentials:
	// Discord uploads are made from a plain GET of it.
	URL string `json:"url"`
	// ID, when set, identifies the file across renames; Path does
	// otherwise.
	ID string `json:"id,omitempty"`
	// FolderID, when set, identifies the file's folder across renames, so
	// a renamed folder keeps its album's settings.
	FolderID string `json:"folder_id,omitempty"`
	Size     int64  `json:"size,omitempty"`
	// Version changes whenever the content does (an ETag, a modification
	// time); a sidecar file is read again only when it changes.
	Version string `json:"version,omitempty"`
	// ShareURL is a permanent public link, used where a link must outlive
	// the request (a video too large to upload). URL by default.
	ShareURL string `json:"share_url,omitempty"`
	// ThumbURL is a small still for grids and previews. The original by
	// default.
	ThumbURL string `json:"thumb_url,omitempty"`
}

// indexPage is one page of the index.
type indexPage struct {
	Files []IndexFile `json:"files"`
	// Next, when set, is the URL of the next page, absolute or relative to
	// this one.
	Next string `json:"next,omitempty"`
}

// fileRef is where an indexed file's bytes are.
type fileRef struct {
	url, share, thumb string
}

// Source implements repo.MediaSource over an HTTP index.
type Source struct {
	indexURL string
	token    string
	client   *http.Client // the index
	stream   *http.Client // file bytes

	// files maps a file's id to its URLs as of the latest listing; nil
	// before the first one.
	mu    sync.RWMutex
	files map[int64]fileRef
}

// New creates the source. token, when set, is sent as a bearer token with
// every request for the index, and with nothing else.
func New(indexURL, token string) *Source {
	stream := &http.Client{}
	if t, ok := http.DefaultTransport.(*http.Transport); ok {
		t = t.Clone()
		t.ResponseHeaderTimeout = streamHeaderTimeout
		stream.Transport = t
	}

	return &Source{
		indexURL: strings.TrimSpace(indexURL),
		token:    strings.TrimSpace(token),
		client:   &http.Client{Timeout: indexTimeout},
		stream:   stream,
	}
}

// ListMedia reads every page of the index and returns the files that sit in
// a folder. A file directly under the root, or with no usable path or URL, is
// left out, as is a second entry for a file already listed.
func (s *Source) ListMedia(ctx context.Context) ([]repo.MediaEntry, error) {
	var entries []repo.MediaEntry

	files := map[int64]fileRef{}
	next := s.indexURL

	for page := 0; next != ""; page++ {
		if page == maxPages {
			return nil, fmt.Errorf("httpsource - ListMedia: the index has more than %d pages", maxPages)
		}

		base, err := url.Parse(next)
		if err != nil {
			return nil, fmt.Errorf("httpsource - ListMedia - page URL %q: %w", next, err)
		}

		p, err := s.fetchPage(ctx, base.String())
		if err != nil {
			return nil, err
		}

		entries = addPage(base, &p, files, entries)

		next = ""
		if p.Next != "" {
			next = resolve(base, p.Next)
		}
	}

	s.mu.Lock()
	s.files = files
	s.mu.Unlock()

	return entries, nil
}

// addPage appends the usable files of page p, read against base, that files
// does not hold yet, and records where each one's bytes are.
func addPage(base *url.URL, p *indexPage, files map[int64]fileRef, entries []repo.MediaEntry) []repo.MediaEntry {
	for i := range p.Files {
		entry, ref, ok := toEntry(base, &p.Files[i])
		if !ok {
			continue
		}

		if _, dup := files[entry.FileID]; dup {
			continue
		}

		files[entry.FileID] = ref
		entries = append(entries, entry)
	}

	return entries
}

// fetchPage reads one page of the index.
func (s *Source) fetchPage(ctx context.Context, pageURL string) (indexPage, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, pageURL, http.NoBody)
	if err != nil {
		return indexPage{}, fmt.Errorf("httpsource - ListMedia - NewRequest: %w", err)
	}

	req.Header.Set("Accept", "application/json")

	if s.token != "" {
		req.Header.Set("Authorization", "Bearer "+s.token)
	}

	resp, err := s.client.Do(req)
	if err != nil {
		return indexPage{}, fmt.Errorf("httpsource - ListMedia - Do: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return indexPage{}, fmt.Errorf("httpsource - ListMedia: the index answered HTTP %d", resp.StatusCode)
	}

	var p indexPage

	body := io.LimitReader(resp.Body, maxIndexBytes+1)
	if err = json.NewDecoder(body).Decode(&p); err != nil {
		return indexPage{}, fmt.Errorf("httpsource - ListMedia - the index is not JSON like {\"files\": [...]}: %w", err)
	}

	return p, nil
}

// toEntry reads one index file, ok false for one the library cannot hold.
func toEntry(base *url.URL, f *IndexFile) (repo.MediaEntry, fileRef, bool) {
	segs := pathSegments(f.Path)
	if len(segs) < 3 || strings.TrimSpace(f.URL) == "" {
		// The root's name, a folder, and the file: anything shorter has no
		// album to go in.
		return repo.MediaEntry{}, fileRef{}, false
	}

	name := segs[len(segs)-1]
	dir := strings.Join(segs[:len(segs)-1], "/")

	kind, ok := entity.KindOfExtension(name)
	if !ok {
		kind = entity.MediaKindFile // the sync keeps it only if it is a sidecar
	}

	id := strings.Join(segs, "/")
	if f.ID != "" {
		id = "id:" + f.ID
	}

	folder := dir
	if f.FolderID != "" {
		folder = "id:" + f.FolderID
	}

	ref := fileRef{url: resolve(base, f.URL)}
	ref.share = ref.url

	if f.ShareURL != "" {
		ref.share = resolve(base, f.ShareURL)
	}

	if f.ThumbURL != "" {
		ref.thumb = resolve(base, f.ThumbURL)
	}

	return repo.MediaEntry{
		FileID:           hashID(id),
		Name:             name,
		ParentFolderName: segs[len(segs)-2],
		ParentFolderID:   hashID(folder),
		ParentPath:       dir,
		Kind:             kind,
		Size:             max(f.Size, 0),
		Version:          f.Version,
	}, ref, true
}

// pathSegments splits p on "/", dropping empty, "." and ".." segments.
func pathSegments(p string) []string {
	var out []string

	for _, seg := range strings.Split(p, "/") {
		seg = strings.TrimSpace(seg)
		if seg != "" && seg != "." && seg != ".." {
			out = append(out, seg)
		}
	}

	return out
}

// resolve reads ref against base; a ref that does not parse is kept as given.
func resolve(base *url.URL, ref string) string {
	u, err := url.Parse(strings.TrimSpace(ref))
	if err != nil {
		return strings.TrimSpace(ref)
	}

	return base.ResolveReference(u).String()
}

// hashID derives a stable, positive id with FNV-64a, as the local source
// does from a path.
func hashID(s string) int64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte(s))                    // hash.Hash.Write never returns an error
	return int64(h.Sum64() & 0x7FFFFFFFFFFFFFFF) //nolint:gosec // masked to the positive range, always fits int64
}

// ref returns where m's bytes are. Before the first listing (a restart, say)
// the index is read on demand.
func (s *Source) ref(ctx context.Context, m *entity.Image) (fileRef, error) {
	s.mu.RLock()
	r, ok := s.files[m.FileID]
	listed := s.files != nil
	s.mu.RUnlock()

	if !ok && !listed {
		if _, err := s.ListMedia(ctx); err != nil {
			return fileRef{}, err
		}

		s.mu.RLock()
		r, ok = s.files[m.FileID]
		s.mu.RUnlock()
	}

	if !ok {
		return fileRef{}, fmt.Errorf("httpsource: %q: %w", m.URL, ErrNotIndexed)
	}

	return r, nil
}

// ResolveDownloadURL returns the file's URL as the index gives it.
func (s *Source) ResolveDownloadURL(ctx context.Context, m entity.Image) (string, error) {
	r, err := s.ref(ctx, &m)
	if err != nil {
		return "", err
	}

	return r.url, nil
}

// ResolveShareURL returns the file's permanent link: share_url, or the URL.
func (s *Source) ResolveShareURL(ctx context.Context, m entity.Image) (string, error) {
	r, err := s.ref(ctx, &m)
	if err != nil {
		return "", err
	}

	return r.share, nil
}

// ThumbURL returns the file's thumb_url, or shareURL when the index gives
// none: the original then serves as its own thumbnail.
func (s *Source) ThumbURL(shareURL string, m entity.Image, _ string) string {
	s.mu.RLock()
	r, ok := s.files[m.FileID]
	s.mu.RUnlock()

	if ok && r.thumb != "" {
		return r.thumb
	}

	return shareURL
}

// OpenMedia streams the file for the viewer's media proxy, forwarding
// byteRange. The thumbnail variant fetches thumb_url, whole, when the index
// gives one, and the original otherwise.
func (s *Source) OpenMedia(ctx context.Context, m entity.Image, variant entity.MediaVariant, byteRange string) (repo.MediaStream, error) {
	r, err := s.ref(ctx, &m)
	if err != nil {
		return repo.MediaStream{}, err
	}

	link, original := r.url, true
	if variant == entity.MediaVariantThumb && r.thumb != "" {
		link, byteRange, original = r.thumb, "", false
	}

	resp, err := s.fetch(ctx, link, byteRange) //nolint:bodyclose // closed by the MediaStream reader
	if err != nil {
		return repo.MediaStream{}, err
	}

	stream := repo.MediaStream{
		Body:          resp.Body,
		ContentType:   resp.Header.Get("Content-Type"),
		ContentLength: resp.ContentLength,
		Partial:       resp.StatusCode == http.StatusPartialContent,
		ContentRange:  resp.Header.Get("Content-Range"),
		Ranged:        original && (resp.StatusCode == http.StatusPartialContent || resp.Header.Get("Accept-Ranges") == "bytes"),
	}

	// A file server may answer octet-stream; the extension is what a
	// browser needs to tell <img> from <video>.
	if ct := entity.ContentTypeOf(m.URL); ct != "application/octet-stream" && original {
		stream.ContentType = ct
	}

	return stream, nil
}

// fetch GETs link, forwarding byteRange, and returns the open response when it
// carries the bytes.
func (s *Source) fetch(ctx context.Context, link, byteRange string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, link, http.NoBody)
	if err != nil {
		return nil, fmt.Errorf("httpsource - OpenMedia - NewRequest: %w", err)
	}

	if byteRange != "" {
		req.Header.Set("Range", byteRange)
	}

	resp, err := s.stream.Do(req)
	if err != nil {
		return nil, fmt.Errorf("httpsource - OpenMedia - Do: %w", err)
	}

	switch resp.StatusCode {
	case http.StatusOK, http.StatusPartialContent:
		return resp, nil
	case http.StatusRequestedRangeNotSatisfiable:
		resp.Body.Close()
		return nil, fmt.Errorf("httpsource - OpenMedia: %w", repo.ErrUnsatisfiableRange)
	default:
		resp.Body.Close()
		return nil, fmt.Errorf("httpsource - OpenMedia: the file server answered HTTP %d", resp.StatusCode)
	}
}
