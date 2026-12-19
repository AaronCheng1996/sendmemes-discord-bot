package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

// ExtPage is one page of another service shown in the dashboard.
type ExtPage struct {
	// Name is the page's path segment: /v1/ext/<name>/.
	Name string `json:"name"`
	// Title labels it in the dashboard's navigation; Name when empty.
	Title string `json:"title"`
	// URL is where the bot fetches it from, e.g. http://curator:8080. A path
	// is kept as the base the page's own paths go under.
	URL string `json:"url"`
	// Key, when set, goes to the service with every request as
	// "Authorization: Bearer <key>", so the service can refuse anything on
	// its network that is not the bot. It never reaches the browser.
	Key string `json:"key,omitempty"`
}

// ExtPages is EXT_PAGES, read as a JSON list and checked whole, so a
// mistake in it stops the bot at start instead of hiding a page.
type ExtPages []ExtPage

// ErrExtPages is wrapped by every complaint about EXT_PAGES.
var ErrExtPages = errors.New("EXT_PAGES")

var (
	extPageName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)
	extPageKey  = regexp.MustCompile(`^[\x21-\x7e]+$`)
)

// UnmarshalText reads and checks the list.
func (p *ExtPages) UnmarshalText(b []byte) error {
	text := strings.TrimSpace(string(b))
	if text == "" {
		*p = nil

		return nil
	}

	var pages []ExtPage
	if err := json.Unmarshal([]byte(text), &pages); err != nil {
		return fmt.Errorf("%w is not a JSON list of pages: %w", ErrExtPages, err)
	}

	seen := map[string]bool{}

	for i := range pages {
		pg := &pages[i]
		pg.Name = strings.TrimSpace(pg.Name)
		pg.Title = strings.TrimSpace(pg.Title)
		pg.URL = strings.TrimSpace(pg.URL)

		if !extPageName.MatchString(pg.Name) {
			return fmt.Errorf("%w: name %q must be 1-32 of a-z, 0-9, - and _", ErrExtPages, pg.Name)
		}

		if seen[pg.Name] {
			return fmt.Errorf("%w: %q is listed twice", ErrExtPages, pg.Name)
		}

		seen[pg.Name] = true

		if why := checkExtURL(pg.URL); why != "" {
			return fmt.Errorf("%w: %s: %s", ErrExtPages, pg.Name, why)
		}

		pg.Key = strings.TrimSpace(pg.Key)
		if pg.Key != "" && !extPageKey.MatchString(pg.Key) {
			return fmt.Errorf("%w: %s: key must be printable ASCII without spaces", ErrExtPages, pg.Name)
		}

		if pg.Title == "" {
			pg.Title = pg.Name
		}
	}

	*p = pages

	return nil
}

// checkExtURL says what is wrong with a page's url, or "".
func checkExtURL(raw string) string {
	u, err := url.Parse(raw)

	switch {
	case err != nil:
		return "url: " + err.Error()
	case u.Scheme != "http" && u.Scheme != "https":
		return "url must be http or https"
	case u.Host == "":
		return "url has no host"
	case u.RawQuery != "" || u.Fragment != "" || u.User != nil:
		return "url must be a plain base, without query, fragment or credentials"
	}

	return ""
}
