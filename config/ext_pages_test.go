package config

import (
	"strings"
	"testing"

	"github.com/caarlos0/env/v11"
)

func TestExtPages(t *testing.T) {
	t.Parallel()

	var p ExtPages
	if err := p.UnmarshalText([]byte(` [{"name":"curator","url":"http://curator:8080"},{"name":"b-2","title":" Two ","url":"https://x/base/"}] `)); err != nil {
		t.Fatal(err)
	}

	if len(p) != 2 || p[0].Title != "curator" || p[1].Title != "Two" {
		t.Errorf("%+v", p)
	}

	if err := p.UnmarshalText([]byte("  ")); err != nil || p != nil {
		t.Errorf("empty: %v %v", p, err)
	}

	for in, want := range map[string]string{
		`curator=http://x`:                                              "not a JSON list",
		`[{"name":"Curator","url":"http://x"}]`:                         "must be 1-32",
		`[{"name":"a","url":"http://x"},{"name":"a","url":"http://y"}]`: "twice",
		`[{"name":"a","url":"ftp://x"}]`:                                "http or https",
		`[{"name":"a","url":"http:///x"}]`:                              "no host",
		`[{"name":"a","url":"http://x/?q=1"}]`:                          "plain base",
		`[{"name":"a","url":"http://user:pw@x"}]`:                       "plain base",
		`[{"name":"` + strings.Repeat("a", 33) + `","url":"http://x"}]`: "must be 1-32",
		`[{"name":"a","url":"http://x","key":"two words"}]`:             "printable ASCII",
		`[{"name":"a","url":"http://x","key":"line\nbreak"}]`:           "printable ASCII",
	} {
		err := p.UnmarshalText([]byte(in))
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", in, err, want)
		}
	}
}

// The env package reads the list through UnmarshalText, so a bad value is
// a start-up error.
func TestExtPagesFromEnv(t *testing.T) {
	t.Setenv("EXT_PAGES", `[{"name":"c","url":"http://c:1"}]`)

	var e Ext
	if err := env.Parse(&e); err != nil || len(e.Pages) != 1 || e.Pages[0].Title != "c" {
		t.Fatalf("%+v %v", e, err)
	}

	t.Setenv("EXT_PAGES", `[{"name":"C","url":"http://c:1"}]`)

	// env does not wrap the error, but its text reaches the log.
	if err := env.Parse(&e); err == nil || !strings.Contains(err.Error(), `EXT_PAGES: name "C"`) {
		t.Errorf("a bad list: %v", err)
	}
}
