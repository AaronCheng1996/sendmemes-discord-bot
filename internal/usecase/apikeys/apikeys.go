// Package apikeys manages the per-client API keys.
package apikeys

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/repo"
)

const (
	// cacheTTL bounds how long a checked key is trusted without asking the
	// database again. The OCR sidecar polls; this keeps that off the DB.
	// Revoking through this use case clears the cache at once.
	cacheTTL = 30 * time.Second
	// touchEvery bounds how often last_used_at is written for one key.
	touchEvery = 5 * time.Minute
	// maxNameLen bounds a key's name.
	maxNameLen = 100
)

type cached struct {
	key   entity.APIKey
	found bool
	until time.Time
}

// UseCase manages API keys.
type UseCase struct {
	repo repo.APIKeysRepo
	now  func() time.Time

	mu      sync.Mutex
	cache   map[string]cached // by hash
	touched map[int64]time.Time
}

// New creates the API keys use case.
func New(r repo.APIKeysRepo) *UseCase {
	return &UseCase{repo: r, now: time.Now, cache: map[string]cached{}, touched: map[int64]time.Time{}}
}

// Create makes a key for name with scopes and returns its secret.
func (uc *UseCase) Create(ctx context.Context, name string, scopes []string, actor string) (entity.APIKey, string, error) {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > maxNameLen {
		return entity.APIKey{}, "", fmt.Errorf("%w: a name of 1 to %d characters is required", entity.ErrInvalidAPIKey, maxNameLen)
	}

	parsed, err := entity.ParseAPIScopes(scopes)
	if err != nil {
		return entity.APIKey{}, "", err
	}

	secret, hash, prefix, err := entity.NewAPIKeySecret()
	if err != nil {
		return entity.APIKey{}, "", err
	}

	key, err := uc.repo.Create(ctx, entity.APIKey{Name: name, Prefix: prefix, Scopes: parsed, CreatedBy: actor}, hash)
	if err != nil {
		return entity.APIKey{}, "", fmt.Errorf("APIKeysUseCase - Create: %w", err)
	}

	return key, secret, nil
}

// List returns every key, newest first.
func (uc *UseCase) List(ctx context.Context) ([]entity.APIKey, error) {
	keys, err := uc.repo.List(ctx)
	if err != nil {
		return nil, fmt.Errorf("APIKeysUseCase - List: %w", err)
	}

	return keys, nil
}

// Revoke disables a key and forgets every cached check, so it stops working
// on this instance at once.
func (uc *UseCase) Revoke(ctx context.Context, id int64) (bool, error) {
	found, err := uc.repo.Revoke(ctx, id)
	if err != nil {
		return false, fmt.Errorf("APIKeysUseCase - Revoke: %w", err)
	}

	uc.mu.Lock()
	clear(uc.cache)
	uc.mu.Unlock()

	return found, nil
}

// Authenticate returns the live key secret belongs to.
func (uc *UseCase) Authenticate(ctx context.Context, secret string) (entity.APIKey, bool, error) {
	if strings.TrimSpace(secret) == "" {
		return entity.APIKey{}, false, nil
	}

	hash := entity.HashAPIKey(secret)
	now := uc.now()

	uc.mu.Lock()
	c, ok := uc.cache[hash]
	uc.mu.Unlock()

	if !ok || now.After(c.until) {
		key, found, err := uc.repo.FindByHash(ctx, hash)
		if err != nil {
			return entity.APIKey{}, false, fmt.Errorf("APIKeysUseCase - Authenticate: %w", err)
		}

		c = cached{key: key, found: found && key.RevokedAt == nil, until: now.Add(cacheTTL)}

		uc.mu.Lock()
		uc.cache[hash] = c
		uc.mu.Unlock()
	}

	if !c.found {
		return entity.APIKey{}, false, nil
	}

	uc.touch(ctx, c.key.ID, now)

	return c.key, true, nil
}

// touch records a use, at most once per touchEvery per key. It is
// best-effort: a failed stamp must not fail the request it came with.
func (uc *UseCase) touch(ctx context.Context, id int64, now time.Time) {
	uc.mu.Lock()
	last := uc.touched[id]
	due := now.Sub(last) >= touchEvery
	if due {
		uc.touched[id] = now
	}
	uc.mu.Unlock()

	if due {
		_ = uc.repo.TouchUsed(ctx, id)
	}
}
