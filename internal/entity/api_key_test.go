package entity_test

import (
	"strings"
	"testing"
	"time"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
	"github.com/stretchr/testify/require"
)

func TestParseAPIScopes(t *testing.T) {
	t.Parallel()

	got, err := entity.ParseAPIScopes([]string{"image-text:work", " runs:write ", "runs:write"})
	require.NoError(t, err)
	require.Equal(t, []entity.APIScope{entity.ScopeRunsWrite, entity.ScopeImageTextWork}, got, "deduped, in table order")

	_, err = entity.ParseAPIScopes([]string{"runs:write", "admin"})
	require.ErrorIs(t, err, entity.ErrInvalidAPIKey)

	_, err = entity.ParseAPIScopes(nil)
	require.ErrorIs(t, err, entity.ErrInvalidAPIKey)
}

func TestNewAPIKeySecret(t *testing.T) {
	t.Parallel()

	a, hashA, prefixA, err := entity.NewAPIKeySecret()
	require.NoError(t, err)
	b, _, _, err := entity.NewAPIKeySecret()
	require.NoError(t, err)

	require.NotEqual(t, a, b)
	require.True(t, strings.HasPrefix(a, "smk_"))
	require.True(t, strings.HasPrefix(a, prefixA))
	require.Len(t, prefixA, 12)
	require.Equal(t, entity.HashAPIKey(a), hashA)
	require.Equal(t, hashA, entity.HashAPIKey(" "+a+" "), "surrounding space does not change the key")
}

func TestAPIKeyAllows(t *testing.T) {
	t.Parallel()

	k := entity.APIKey{Scopes: []entity.APIScope{entity.ScopeRunsWrite}}
	require.True(t, k.Allows(entity.ScopeRunsWrite))
	require.False(t, k.Allows(entity.ScopeImageTextWork))

	now := time.Now()
	k.RevokedAt = &now
	require.False(t, k.Allows(entity.ScopeRunsWrite), "revoked")
}

// Every scope the legacy ingest key opens must exist in the table.
func TestLegacyIngestScopesExist(t *testing.T) {
	t.Parallel()

	for _, s := range entity.LegacyIngestScopes() {
		_, err := entity.ParseAPIScopes([]string{string(s)})
		require.NoError(t, err, s)
	}
}
