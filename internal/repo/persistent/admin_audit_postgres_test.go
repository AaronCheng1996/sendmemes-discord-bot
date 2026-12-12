package persistent

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestDecodeAuditMetadata(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		raw  string
		want map[string]any
	}{
		{"object", `{"selection":"rating","enabled":true}`, map[string]any{"selection": "rating", "enabled": true}},
		{"json null from a nil map", `null`, map[string]any{}},
		{"no bytes", ``, map[string]any{}},
		{"empty object", `{}`, map[string]any{}},
		{"array kept under value", `[1,2]`, map[string]any{"value": []any{float64(1), float64(2)}}},
		{"scalar kept under value", `"x"`, map[string]any{"value": "x"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got, err := decodeAuditMetadata([]byte(tc.raw))
			require.NoError(t, err)
			require.Equal(t, tc.want, got)
		})
	}

	_, err := decodeAuditMetadata([]byte(`{`))
	require.Error(t, err)
}
