package localfs

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/repo"
)

// errMalformedRange marks a Range header this source will not honor (bad
// syntax, or several ranges at once). RFC 9110 lets a server ignore such a
// header and send the whole file, which is what OpenMedia does.
var errMalformedRange = errors.New("malformed range")

// OpenMedia opens m's file for the viewer's media proxy. There is no thumbnail
// service on a plain directory, so both variants return the original; byte
// ranges are honored so a video can seek.
//
// The path is rebuilt from the album name and filename the same way
// ResolveDownloadURL builds its /media/* URL, so it shares that method's
// limitation: a file nested below its album folder is not found.
func (s *Source) OpenMedia(_ context.Context, m entity.Image, _ entity.MediaVariant, byteRange string) (repo.MediaStream, error) {
	full, ok := s.resolve(filepath.Join(m.AlbumName, m.URL))
	if !ok {
		return repo.MediaStream{}, fmt.Errorf("localfs - OpenMedia - path escapes root: %q", m.URL)
	}

	f, err := os.Open(full)
	if err != nil {
		return repo.MediaStream{}, fmt.Errorf("localfs - OpenMedia - Open: %w", err)
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return repo.MediaStream{}, fmt.Errorf("localfs - OpenMedia - Stat: %w", err)
	}
	size := info.Size()
	whole := repo.MediaStream{Body: f, ContentType: entity.ContentTypeOf(m.URL), ContentLength: size, Ranged: true}

	if strings.TrimSpace(byteRange) == "" {
		return whole, nil
	}
	start, end, err := parseByteRange(byteRange, size)
	switch {
	case errors.Is(err, repo.ErrUnsatisfiableRange):
		f.Close()
		return repo.MediaStream{}, fmt.Errorf("localfs - OpenMedia: %w", err)
	case err != nil:
		return whole, nil
	}

	if _, err := f.Seek(start, io.SeekStart); err != nil {
		f.Close()
		return repo.MediaStream{}, fmt.Errorf("localfs - OpenMedia - Seek: %w", err)
	}
	length := end - start + 1
	return repo.MediaStream{
		Body:          readCloser{Reader: io.LimitReader(f, length), Closer: f},
		ContentType:   whole.ContentType,
		ContentLength: length,
		Partial:       true,
		ContentRange:  fmt.Sprintf("bytes %d-%d/%d", start, end, size),
		Ranged:        true,
	}, nil
}

type readCloser struct {
	io.Reader
	io.Closer
}

// resolve joins rel onto the root and rejects anything that lands outside it.
// Join+Clean alone does not stop "../" escapes; the prefix check does.
func (s *Source) resolve(rel string) (string, bool) {
	full := filepath.Clean(filepath.Join(s.root, rel))
	if full == s.root || !strings.HasPrefix(full, s.root+string(os.PathSeparator)) {
		return "", false
	}
	return full, true
}

// parseByteRange parses a single-range "bytes=" header against a file of size
// bytes, returning the inclusive [start, end] it selects. It understands the
// three forms a media element sends: "a-b", "a-" and the suffix form "-n".
func parseByteRange(header string, size int64) (int64, int64, error) {
	spec, ok := strings.CutPrefix(strings.TrimSpace(header), "bytes=")
	if !ok || strings.Contains(spec, ",") {
		return 0, 0, errMalformedRange
	}
	first, last, ok := strings.Cut(strings.TrimSpace(spec), "-")
	if !ok {
		return 0, 0, errMalformedRange
	}

	if first == "" {
		return parseSuffixRange(last, size)
	}

	start, err := strconv.ParseInt(first, 10, 64)
	if err != nil || start < 0 {
		return 0, 0, errMalformedRange
	}
	if start >= size {
		return 0, 0, repo.ErrUnsatisfiableRange
	}
	end := size - 1

	if last != "" {
		e, err := strconv.ParseInt(last, 10, 64)
		if err != nil || e < start {
			return 0, 0, errMalformedRange
		}
		end = min(e, size-1)
	}
	return start, end, nil
}

// parseSuffixRange handles "bytes=-n": the final n bytes of the file.
func parseSuffixRange(last string, size int64) (int64, int64, error) {
	n, err := strconv.ParseInt(last, 10, 64)
	if err != nil || n < 0 {
		return 0, 0, errMalformedRange
	}

	if n == 0 || size == 0 {
		return 0, 0, repo.ErrUnsatisfiableRange
	}

	n = min(n, size)

	return size - n, size - 1, nil
}
