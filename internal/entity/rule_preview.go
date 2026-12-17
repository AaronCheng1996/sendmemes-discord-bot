package entity

import (
	"errors"
	"time"
)

// ErrRuleNotFound is returned when no delivery rule has the requested id.
var ErrRuleNotFound = errors.New("rule not found")

// SchedulePreview says what a schedule string means: whether it parses, how
// it reads, and when it would fire next. Invalid input is a normal answer
// (Valid false, Error set), not a failure — the rule editor asks on every
// keystroke.
type SchedulePreview struct {
	Valid       bool   `json:"valid"`
	Error       string `json:"error"`
	Description string `json:"description"`
	// NextRuns are the upcoming fire times, soonest first, as if the schedule
	// started now. Never nil, so it always serializes as a list.
	NextRuns []time.Time `json:"next_runs"`
}

// RulePreview is what a delivery rule will do next: when it fires, and for a
// scheduled rule, which albums its next draw could pick and how likely each
// one is. Event-triggered rules only fill AlbumsInScope; every list is empty
// rather than nil so it always serializes as a list.
type RulePreview struct {
	RuleID      int64          `json:"rule_id"`
	TriggerType string         `json:"trigger_type"`
	Selection   AlbumSelection `json:"selection"`
	// NextRuns is filled for any rule with a send_interval.
	NextRuns []time.Time `json:"next_runs"`
	// IntervalError explains why NextRuns is empty for a rule whose interval
	// does not parse.
	IntervalError string `json:"interval_error"`
	// AlbumsInScope counts the albums the rule's filter covers that are not
	// missing.
	AlbumsInScope int `json:"albums_in_scope"`
	// CatalogUnposted counts, for a catalog rule, the albums in scope with
	// files that its forum has no post for yet: what a backfill would post.
	CatalogUnposted int `json:"catalog_unposted"`
	// EligibleAlbums counts the albums the next draw may pick without the
	// history window resetting; 0 when it has to reset.
	EligibleAlbums int `json:"eligible_albums"`
	// Recent is the history window the next draw skips, newest first.
	Recent []RecentSend `json:"recent"`
	// Candidates are what the next draw could pick, most likely first and at
	// most a page of them. When nothing is eligible they are the fallback
	// pool the reset window draws from.
	Candidates []DrawCandidate `json:"candidates"`
}
