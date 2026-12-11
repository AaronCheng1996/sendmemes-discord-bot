package viewer

import (
	"testing"
	"time"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
	"github.com/stretchr/testify/require"
)

func fixedSigner(key string, at time.Time) *Signer {
	s := NewSigner(key, time.Hour)
	s.now = func() time.Time { return at }
	return s
}

func TestSignerRoundTrip(t *testing.T) {
	t.Parallel()

	at := time.Unix(1_700_000_000, 0)
	s := fixedSigner("viewer-key", at)

	exp, sig := s.Sign(42, entity.MediaVariantThumb)
	require.True(t, s.Verify(42, entity.MediaVariantThumb, exp, sig))

	// Bound to the file, the variant, the expiry and the key.
	require.False(t, s.Verify(43, entity.MediaVariantThumb, exp, sig))
	require.False(t, s.Verify(42, entity.MediaVariantOriginal, exp, sig))
	require.False(t, s.Verify(42, entity.MediaVariantThumb, exp+3600, sig))
	require.False(t, fixedSigner("rotated-key", at).Verify(42, entity.MediaVariantThumb, exp, sig))
}

// URLs minted within one window are identical, so the browser cache can reuse
// a thumbnail across visits; they stay valid for at least one more window.
func TestSignerIsStableWithinAWindowAndExpires(t *testing.T) {
	t.Parallel()

	start := time.Unix(1_700_000_000, 0).Truncate(time.Hour)
	exp1, sig1 := fixedSigner("k", start.Add(time.Minute)).Sign(7, entity.MediaVariantOriginal)
	exp2, sig2 := fixedSigner("k", start.Add(59*time.Minute)).Sign(7, entity.MediaVariantOriginal)
	require.Equal(t, exp1, exp2)
	require.Equal(t, sig1, sig2)

	require.True(t, fixedSigner("k", start.Add(119*time.Minute)).Verify(7, entity.MediaVariantOriginal, exp1, sig1))
	require.False(t, fixedSigner("k", start.Add(2*time.Hour)).Verify(7, entity.MediaVariantOriginal, exp1, sig1))
}

func TestSignerWithoutKeyVerifiesNothing(t *testing.T) {
	t.Parallel()

	s := fixedSigner("", time.Unix(1_700_000_000, 0))
	exp, sig := s.Sign(1, entity.MediaVariantThumb)
	require.Empty(t, sig)
	require.False(t, s.Verify(1, entity.MediaVariantThumb, exp, sig))
	require.False(t, s.Verify(1, entity.MediaVariantThumb, exp, "anything"))
}
