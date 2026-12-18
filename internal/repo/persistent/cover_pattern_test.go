package persistent

import (
	"regexp"
	"testing"
)

func TestCoverPattern(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		names []string
		want  string
		match []string
		miss  []string
	}{
		{
			name: "default", names: nil, want: `^(cover|_cover)\.`,
			match: []string{"cover.jpg", "_cover.png", "COVER.JPG"},
			miss:  []string{"covers.jpg", "my_cover.jpg", "cover"},
		},
		{
			name: "blank entries fall back to the default", names: []string{" ", ""}, want: `^(cover|_cover)\.`,
		},
		{
			name: "custom names are quoted", names: []string{"folder", " 00.cover "}, want: `^(folder|00\.cover)\.`,
			match: []string{"folder.jpg", "00.cover.webp"},
			miss:  []string{"00xcover.jpg", "cover.jpg"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := coverPattern(tt.names)
			if got != tt.want {
				t.Fatalf("coverPattern(%q) = %q, want %q", tt.names, got, tt.want)
			}

			// Go's RE2 agrees with PostgreSQL on this subset (anchors,
			// alternation, escaped dots), so it stands in for ~* here.
			re := regexp.MustCompile("(?i)" + got)
			expectMatches(t, re, tt.match, true)
			expectMatches(t, re, tt.miss, false)
		})
	}
}

func expectMatches(t *testing.T, re *regexp.Regexp, names []string, want bool) {
	t.Helper()

	for _, n := range names {
		if got := re.MatchString(n); got != want {
			t.Errorf("%s matching %q = %v, want %v", re, n, got, want)
		}
	}
}
