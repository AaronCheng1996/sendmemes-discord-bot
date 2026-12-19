package entity

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// APIScope names one thing an API key may do. A key carries a list of them,
// so each client (the crawler, the OCR sidecar, a plugin) gets a key that
// opens exactly what it calls and nothing else.
type APIScope string

const (
	// ScopeRunsWrite reports task runs: POST and PATCH /v1/runs.
	ScopeRunsWrite APIScope = "runs:write"
	// ScopeImageTextWork works the OCR queue: /v1/image-text/*.
	ScopeImageTextWork APIScope = "image-text:work"
	// ScopeEventsRead polls the event feed: GET /v1/events.
	ScopeEventsRead APIScope = "events:read"
	// ScopeAnnotationsWork works an annotation queue: /v1/annotations/*.
	ScopeAnnotationsWork APIScope = "annotations:work"
)

// APIScopeSpec describes a scope for the dashboard.
type APIScopeSpec struct {
	Scope APIScope `json:"scope"`
	Help  string   `json:"help"`
}

// APIScopes lists every scope a key can be given.
func APIScopes() []APIScopeSpec {
	return []APIScopeSpec{
		{Scope: ScopeRunsWrite, Help: "Report task runs to the run log (POST/PATCH /v1/runs)"},
		{Scope: ScopeImageTextWork, Help: "Work the OCR queue: fetch pending pictures, save their text (/v1/image-text/*)"},
		{Scope: ScopeEventsRead, Help: "Poll the event feed (GET /v1/events)"},
		{Scope: ScopeAnnotationsWork, Help: "Work an annotation queue: fetch pending files, save what was found on them (/v1/annotations/*)"},
	}
}

// LegacyIngestScopes is what the single ingest key (INGEST_API_KEY, or the
// one set on the dashboard) opens: everything it guarded before per-client
// keys existed, so an existing client keeps working unchanged.
func LegacyIngestScopes() []APIScope {
	return []APIScope{ScopeRunsWrite, ScopeImageTextWork}
}

// ErrInvalidAPIKey is returned for a key that cannot be created as asked: no
// name, no scope, or a scope that does not exist.
var ErrInvalidAPIKey = errors.New("invalid api key")

// ParseAPIScopes validates and dedupes a requested scope list, keeping the
// order of APIScopes.
func ParseAPIScopes(in []string) ([]APIScope, error) {
	want := map[APIScope]bool{}
	for _, s := range in {
		want[APIScope(strings.TrimSpace(s))] = true
	}

	out := make([]APIScope, 0, len(want))
	for _, spec := range APIScopes() {
		if want[spec.Scope] {
			out = append(out, spec.Scope)
			delete(want, spec.Scope)
		}
	}

	for s := range want {
		return nil, fmt.Errorf("%w: unknown scope %q", ErrInvalidAPIKey, s)
	}

	if len(out) == 0 {
		return nil, fmt.Errorf("%w: give the key at least one scope", ErrInvalidAPIKey)
	}

	return out, nil
}

// APIKey is one client's credential. The secret itself is never stored: only
// its hash, and a short prefix so a person can tell keys apart.
type APIKey struct {
	ID         int64      `json:"id"`
	Name       string     `json:"name"`
	Prefix     string     `json:"prefix"`
	Scopes     []APIScope `json:"scopes"`
	CreatedBy  string     `json:"created_by,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at,omitempty"`
	RevokedAt  *time.Time `json:"revoked_at,omitempty"`
}

// Allows reports whether the key may act within scope. A revoked key may not.
func (k *APIKey) Allows(scope APIScope) bool {
	return k.RevokedAt == nil && slices.Contains(k.Scopes, scope)
}

// apiKeyPrefix marks a secret as one of these keys, which helps a secret
// scanner and a person reading a config file alike.
const apiKeyPrefix = "smk_"

// apiKeyShownPrefix is how much of a secret the dashboard shows.
const apiKeyShownPrefix = len(apiKeyPrefix) + 8

// NewAPIKeySecret makes a fresh secret and returns it with its hash and the
// prefix to show for it.
func NewAPIKeySecret() (secret, hash, prefix string, err error) {
	buf := make([]byte, 32)
	if _, err = rand.Read(buf); err != nil {
		return "", "", "", fmt.Errorf("NewAPIKeySecret: %w", err)
	}

	secret = apiKeyPrefix + base64.RawURLEncoding.EncodeToString(buf)

	return secret, HashAPIKey(secret), secret[:apiKeyShownPrefix], nil
}

// HashAPIKey is how a secret is stored and looked up. The secrets are 256
// random bits, so a plain SHA-256 is enough; there is nothing to brute-force.
func HashAPIKey(secret string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(secret)))
	return hex.EncodeToString(sum[:])
}
