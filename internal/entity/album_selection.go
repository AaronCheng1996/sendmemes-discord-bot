package entity

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

// AlbumSelection is how a scheduled rule chooses between the albums it may
// send. It only changes the odds: history exclusion, the rule's album filter
// and the missing-album exclusion decide which albums are in the running at
// all, whichever selection is set.
type AlbumSelection string

const (
	// SelectionUniform gives every eligible album the same chance. It is the
	// default, and how every scheduled draw worked before selection existed.
	SelectionUniform AlbumSelection = "uniform"
	// SelectionRating weights each eligible album by its positive_rating:
	// weight = 1 + max(positive_rating, 0). An album nobody has reacted to
	// keeps a chance (weight 1), so a new album is not starved by the old
	// favorites, while an album with 4 reactions is five times as likely.
	SelectionRating AlbumSelection = "rating"
)

var (
	// ErrInvalidSelection is returned for a selection that is neither
	// uniform nor rating.
	ErrInvalidSelection = errors.New("invalid selection")
	// ErrNoAlbumsInScope means a scheduled draw had nothing to pick from: the
	// rule's filter covers no album that is not missing.
	ErrNoAlbumsInScope = errors.New("no albums in scope")
)

// SelectionSpec describes one selection, for the dashboard's menu.
type SelectionSpec struct {
	Selection AlbumSelection `json:"selection"`
	Label     string         `json:"label"`
	Help      string         `json:"help"`
}

// Selections lists every selection, the default first.
func Selections() []SelectionSpec {
	return []SelectionSpec{
		{SelectionUniform, "Uniform", "Every eligible album is equally likely"},
		{SelectionRating, "Weighted by rating", "Weight = 1 + rating; negative ratings count as 0"},
	}
}

// ParseAlbumSelection validates a selection string. Empty means uniform, so a
// client that predates the field keeps the old behavior; anything else
// unknown is an error rather than a silent fallback.
func ParseAlbumSelection(s string) (AlbumSelection, error) {
	switch sel := AlbumSelection(strings.TrimSpace(s)); sel {
	case "":
		return SelectionUniform, nil
	case SelectionUniform, SelectionRating:
		return sel, nil
	default:
		return "", fmt.Errorf("%w: %q (want uniform or rating)", ErrInvalidSelection, s)
	}
}

// Weight is an album's relative chance of being drawn under s. Anything but
// SelectionRating — the zero value included — is uniform.
func (s AlbumSelection) Weight(positiveRating int) float64 {
	if s != SelectionRating {
		return 1
	}

	return float64(1 + max(positiveRating, 0))
}

// DrawCandidate is one album a scheduled draw could pick, with what decides its
// chance. Probability is filled in by DrawPlan; a candidate read straight from
// the repository leaves it zero.
type DrawCandidate struct {
	AlbumID        int    `json:"album_id"`
	AlbumName      string `json:"album_name"`
	PositiveRating int    `json:"positive_rating"`
	MediaCount     int    `json:"media_count"`
	// VideoCount is how many of the album's live files are videos. A rule set
	// to Video mode can only post from an album that has one.
	VideoCount  int     `json:"video_count"`
	Probability float64 `json:"probability"`
}

// ForSendMode narrows the albums in a rule's scope to the ones its send-mode
// override can post from. Only a mode that needs a video (Video) narrows
// anything: an album without one has nothing to post in that mode, and drawing
// it would fail the send. Every other mode, and no override at all, keeps the
// scope as it is.
func ForSendMode(inScope []DrawCandidate, mode AlbumSendMode) []DrawCandidate {
	if spec, ok := LookupSendMode(mode); !ok || !spec.NeedsVideo {
		return inScope
	}

	out := make([]DrawCandidate, 0, len(inScope))
	for _, c := range inScope {
		if c.VideoCount > 0 {
			out = append(out, c)
		}
	}

	return out
}

// RecentSend is one album inside the anti-repeat history window: among the
// most recently sent albums library-wide, which a scheduled draw skips.
type RecentSend struct {
	AlbumID    int       `json:"album_id"`
	AlbumName  string    `json:"album_name"`
	LastSentAt time.Time `json:"last_sent_at"`
}

// DrawPlan is everything a scheduled draw decides before it rolls the dice: the
// albums in the rule's scope, the history window it skips, and the pool left
// over with each album's chance. The scheduler picks from Pool; the rule
// preview shows it.
type DrawPlan struct {
	// InScope counts the albums the rule's filter covers that are not missing.
	InScope int
	// Recent is the history window, newest first. It is global — the albums
	// most recently sent by any rule — exactly as the exclusion applies it.
	Recent []RecentSend
	// Pool is what the draw picks from, most likely first, Probability filled.
	Pool []DrawCandidate
	// Fallback reports that the history window covered every album in scope,
	// so the window reset and Pool is the whole scope again.
	Fallback bool
}

// Eligible is how many albums the draw may pick without resetting the history
// window: the pool, unless the pool is the fallback.
func (p DrawPlan) Eligible() int {
	if p.Fallback {
		return 0
	}

	return len(p.Pool)
}

// NewDrawPlan applies the history window to the albums in scope and weights
// what is left under sel. When the window covers everything in scope the
// window resets — the whole scope becomes the pool — so a scheduler never
// stalls on a small library.
func NewDrawPlan(inScope []DrawCandidate, recent []RecentSend, sel AlbumSelection) DrawPlan {
	skip := make(map[int]struct{}, len(recent))
	for _, r := range recent {
		skip[r.AlbumID] = struct{}{}
	}

	pool := make([]DrawCandidate, 0, len(inScope))
	for _, c := range inScope {
		if _, recentlySent := skip[c.AlbumID]; !recentlySent {
			pool = append(pool, c)
		}
	}

	fallback := false

	if len(pool) == 0 && len(inScope) > 0 {
		pool = append(pool, inScope...)
		fallback = true
	}

	return DrawPlan{
		InScope:  len(inScope),
		Recent:   recent,
		Pool:     sel.withProbabilities(pool),
		Fallback: fallback,
	}
}

// withProbabilities fills each candidate's chance under s and orders the pool
// most likely first (ties by album id, so the order is stable). It sorts pool
// in place.
func (s AlbumSelection) withProbabilities(pool []DrawCandidate) []DrawCandidate {
	total := 0.0
	for _, c := range pool {
		total += s.Weight(c.PositiveRating)
	}

	for i := range pool {
		pool[i].Probability = s.Weight(pool[i].PositiveRating) / total
	}

	sort.SliceStable(pool, func(i, j int) bool {
		if pool[i].Probability != pool[j].Probability {
			return pool[i].Probability > pool[j].Probability
		}

		return pool[i].AlbumID < pool[j].AlbumID
	})

	return pool
}

// Pick draws one album from the pool. r must be uniform in [0, 1); it is a
// parameter rather than drawn here so the choice is reproducible in tests.
// Reports false only when the pool is empty.
func (p DrawPlan) Pick(r float64) (DrawCandidate, bool) {
	if len(p.Pool) == 0 {
		return DrawCandidate{}, false
	}

	acc := 0.0
	for _, c := range p.Pool {
		acc += c.Probability
		if r < acc {
			return c, true
		}
	}

	// Probabilities may sum to a hair under 1; r landing in that gap belongs
	// to the last candidate.
	return p.Pool[len(p.Pool)-1], true
}
