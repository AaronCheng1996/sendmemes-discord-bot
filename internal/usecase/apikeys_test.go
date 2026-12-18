package usecase_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
	apikeysuc "github.com/AaronCheng1996/sendmemes-discord-bot/internal/usecase/apikeys"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

// The secret is returned once and only its hash is stored; the key is made
// with the requested scopes, normalized.
func TestAPIKeyCreateStoresOnlyTheHash(t *testing.T) {
	t.Parallel()

	repo := NewMockAPIKeysRepo(gomock.NewController(t))
	uc := apikeysuc.New(repo)
	ctx := context.Background()

	var storedHash string

	repo.EXPECT().Create(ctx, gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, k entity.APIKey, hash string) (entity.APIKey, error) {
			storedHash = hash
			require.Equal(t, "crawler", k.Name)
			require.Equal(t, []entity.APIScope{entity.ScopeRunsWrite}, k.Scopes)
			require.Equal(t, "dash", k.CreatedBy)
			k.ID = 4

			return k, nil
		})

	key, secret, err := uc.Create(ctx, " crawler ", []string{"runs:write", " runs:write"}, "dash")
	require.NoError(t, err)
	require.Equal(t, int64(4), key.ID)
	require.True(t, strings.HasPrefix(secret, key.Prefix))
	require.Equal(t, entity.HashAPIKey(secret), storedHash)
	require.NotContains(t, storedHash, secret)
}

func TestAPIKeyCreateRefusesBadInput(t *testing.T) {
	t.Parallel()

	uc := apikeysuc.New(NewMockAPIKeysRepo(gomock.NewController(t)))
	ctx := context.Background()

	for name, c := range map[string]struct {
		name   string
		scopes []string
	}{
		"no name":       {"", []string{"runs:write"}},
		"no scope":      {"x", nil},
		"unknown scope": {"x", []string{"albums:delete"}},
	} {
		_, _, err := uc.Create(ctx, c.name, c.scopes, "")
		require.ErrorIs(t, err, entity.ErrInvalidAPIKey, name)
	}
}

// A checked key is cached, so a polling client does not hit the database on
// every request; revoking clears the cache at once, and a revoked key is not
// found.
func TestAPIKeyAuthenticateCachesAndRevokeClears(t *testing.T) {
	t.Parallel()

	repo := NewMockAPIKeysRepo(gomock.NewController(t))
	uc := apikeysuc.New(repo)
	ctx := context.Background()
	hash := entity.HashAPIKey("smk_secret")
	live := entity.APIKey{ID: 9, Name: "ocr", Scopes: []entity.APIScope{entity.ScopeImageTextWork}}

	repo.EXPECT().FindByHash(ctx, hash).Return(live, true, nil).Times(1)
	repo.EXPECT().TouchUsed(ctx, int64(9)).Return(nil).Times(1)

	for range 3 {
		k, found, err := uc.Authenticate(ctx, "smk_secret")
		require.NoError(t, err)
		require.True(t, found)
		require.Equal(t, "ocr", k.Name)
	}

	repo.EXPECT().Revoke(ctx, int64(9)).Return(true, nil)
	found, err := uc.Revoke(ctx, 9)
	require.NoError(t, err)
	require.True(t, found)

	revoked := live
	now := time.Now()
	revoked.RevokedAt = &now
	repo.EXPECT().FindByHash(ctx, hash).Return(revoked, true, nil)

	_, found, err = uc.Authenticate(ctx, "smk_secret")
	require.NoError(t, err)
	require.False(t, found, "a revoked key is not found")

	_, found, err = uc.Authenticate(ctx, "  ")
	require.NoError(t, err)
	require.False(t, found, "a blank secret is never looked up")
}
