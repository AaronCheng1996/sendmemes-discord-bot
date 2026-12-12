package entity_test

import (
	"strings"
	"testing"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
	"github.com/stretchr/testify/require"
)

func TestNormalizeSearchTextFoldsWhatOCRScatters(t *testing.T) {
	t.Parallel()

	require.Equal(t, "whenyou哈哈", entity.NormalizeSearchText(" When\tYOU\n哈 哈 "))
	require.Equal(t, "wtf123", entity.NormalizeSearchText("ＷＴＦ　１２３"), "full-width letters, digits and space")
	require.Empty(t, entity.NormalizeSearchText(" \n\t "))
}

func TestImageTextSearchTextKeepsBothRenderingsApart(t *testing.T) {
	t.Parallel()

	only := entity.ImageText{Text: "這是 測試"}
	require.Equal(t, "這是測試", only.SearchText())

	both := entity.ImageText{Text: "这是软件", TextHant: "這是軟體"}
	got := both.SearchText()
	require.Contains(t, got, "这是软件")
	require.Contains(t, got, "這是軟體")
	require.NotContains(t, got, "软件這", "a query must not match across the join")
}

func TestImageTextNormalize(t *testing.T) {
	t.Parallel()

	ok := entity.ImageText{Status: " Done ", Text: "  hi  ", Engine: " rapidocr "}
	require.NoError(t, ok.Normalize())
	require.Equal(t, entity.ImageTextDone, ok.Status)
	require.Equal(t, "hi", ok.Text)
	require.Equal(t, "rapidocr", ok.Engine)

	failed := entity.ImageText{Status: "failed", Text: "stale", TextHant: "stale", Error: "boom"}
	require.NoError(t, failed.Normalize())
	require.Empty(t, failed.Text)
	require.Empty(t, failed.TextHant)
	require.Equal(t, "boom", failed.Error)

	bad := entity.ImageText{Status: "maybe"}
	require.ErrorIs(t, bad.Normalize(), entity.ErrInvalidImageText)

	long := entity.ImageText{Status: "done", Text: strings.Repeat("字", 30000)}
	require.NoError(t, long.Normalize())
	require.LessOrEqual(t, len(long.Text), 20000)
}
