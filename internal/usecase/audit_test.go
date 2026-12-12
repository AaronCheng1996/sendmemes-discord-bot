package usecase_test

import (
	"context"
	"testing"
	"time"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/repo"
	adminuc "github.com/AaronCheng1996/sendmemes-discord-bot/internal/usecase/admin"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

func TestListAuditLogsPagesWithTotal(t *testing.T) {
	t.Parallel()

	uc, m := adminUseCase(t)
	ctx := context.Background()
	q := repo.AuditLogListQuery{Action: "rule.update", TargetType: "delivery_rule"}
	at := time.Date(2026, 12, 12, 1, 0, 0, 0, time.UTC)
	page := []entity.AdminAuditLog{
		{ID: 9, Actor: "aaron", Action: "rule.update", TargetType: "delivery_rule", TargetID: "4", Metadata: map[string]any{"selection": "rating"}, CreatedAt: at},
		{ID: 7, Actor: "api_key", Action: "rule.update", TargetType: "delivery_rule", TargetID: "1", Metadata: map[string]any{}, CreatedAt: at.Add(-time.Hour)},
	}

	m.audit.EXPECT().List(ctx, q, 20, 2).Return(page, nil)
	m.audit.EXPECT().Count(ctx, q).Return(23, nil)

	items, total, err := uc.ListAuditLogs(ctx, q, 20, 2)
	require.NoError(t, err)
	require.Equal(t, page, items)
	require.Equal(t, 23, total)
}

func TestListAuditLogsErrors(t *testing.T) {
	t.Parallel()

	ctx := context.Background()

	t.Run("list", func(t *testing.T) {
		t.Parallel()

		uc, m := adminUseCase(t)
		m.audit.EXPECT().List(ctx, gomock.Any(), 0, 50).Return(nil, errBoom)

		_, _, err := uc.ListAuditLogs(ctx, repo.AuditLogListQuery{}, 0, 50)
		require.ErrorIs(t, err, errBoom)
	})

	t.Run("count", func(t *testing.T) {
		t.Parallel()

		uc, m := adminUseCase(t)
		m.audit.EXPECT().List(ctx, gomock.Any(), 0, 50).Return([]entity.AdminAuditLog{}, nil)
		m.audit.EXPECT().Count(ctx, gomock.Any()).Return(0, errBoom)

		_, _, err := uc.ListAuditLogs(ctx, repo.AuditLogListQuery{}, 0, 50)
		require.ErrorIs(t, err, errBoom)
	})
}

func TestListAuditActions(t *testing.T) {
	t.Parallel()

	uc, m := adminUseCase(t)
	ctx := context.Background()

	m.audit.EXPECT().Actions(ctx).Return([]string{"album.update", "rule.update"}, nil)

	got, err := uc.ListAuditActions(ctx)
	require.NoError(t, err)
	require.Equal(t, []string{"album.update", "rule.update"}, got)
}

// TestAuditWithoutStore covers a use case built without an audit repository,
// which RecordAudit already tolerates: the trail reads as empty, not an error.
func TestAuditWithoutStore(t *testing.T) {
	t.Parallel()

	ctrl := gomock.NewController(t)
	uc := adminuc.New(
		NewMockAlbumsRepo(ctrl), NewMockImagesRepo(ctrl), NewMockImages(ctrl), NewMockRules(ctrl),
		NewMockAppSettings(ctrl), nil, NewMockSyncEventsRepo(ctrl), NewMockTaskRuns(ctrl),
		NewMockSystemRepo(ctrl), NewMockStatsRepo(ctrl), NewMockAdminRuntime(ctrl), NewMockJobs(ctrl), entity.AlbumSendModeRandom,
	)
	ctx := context.Background()

	items, total, err := uc.ListAuditLogs(ctx, repo.AuditLogListQuery{}, 0, 50)
	require.NoError(t, err)
	require.Empty(t, items)
	require.NotNil(t, items)
	require.Zero(t, total)

	actions, err := uc.ListAuditActions(ctx)
	require.NoError(t, err)
	require.Empty(t, actions)
	require.NotNil(t, actions)
}
