package usecase_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/repo"
	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/usecase/imagetext"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

var errAuditDown = errors.New("audit down")

type imageTextMocks struct {
	texts  *MockImageTextsRepo
	images *MockImagesRepo
	source *MockMediaSource
	runs   *MockTaskRunsRepo
	audit  *MockAdminAuditRepo
}

func imageTextUseCase(t *testing.T) (*imagetext.UseCase, imageTextMocks) {
	t.Helper()

	ctl := gomock.NewController(t)
	m := imageTextMocks{
		texts:  NewMockImageTextsRepo(ctl),
		images: NewMockImagesRepo(ctl),
		source: NewMockMediaSource(ctl),
		runs:   NewMockTaskRunsRepo(ctl),
		audit:  NewMockAdminAuditRepo(ctl),
	}

	return imagetext.New(m.texts, m.images, m.source, m.runs, m.audit), m
}

func picture(id int) entity.Image {
	return entity.Image{ID: id, Kind: entity.MediaKindImage, Source: entity.MediaSourcePCloud}
}

// The reader is only ever handed live pictures from a managed source: a video,
// a deleted file or a hand-added URL is "not found" to it.
func TestImageTextRefusesWhatItCannotRead(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	deleted := time.Now()

	for name, img := range map[string]entity.Image{
		"video":   {ID: 1, Kind: entity.MediaKindVideo, Source: entity.MediaSourcePCloud},
		"deleted": {ID: 1, Kind: entity.MediaKindImage, Source: entity.MediaSourcePCloud, DeletedAt: &deleted},
		"url":     {ID: 1, Kind: entity.MediaKindImage, Source: "url"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			uc, m := imageTextUseCase(t)
			m.images.EXPECT().GetByID(ctx, 1).Return(img, nil).Times(2)

			_, err := uc.OpenMedia(ctx, 1)
			require.ErrorIs(t, err, entity.ErrImageTextNotFound)

			_, err = uc.Save(ctx, 1, &entity.ImageText{Status: entity.ImageTextDone})
			require.ErrorIs(t, err, entity.ErrImageTextNotFound)
		})
	}
}

// The reader always gets the original: pCloud thumbnails are too small to
// read a long screenshot.
func TestImageTextOpenMediaStreamsTheOriginal(t *testing.T) {
	t.Parallel()

	uc, m := imageTextUseCase(t)
	ctx := context.Background()

	m.images.EXPECT().GetByID(ctx, 5).Return(picture(5), nil)
	m.source.EXPECT().OpenMedia(ctx, picture(5), entity.MediaVariantOriginal, "").
		Return(repo.MediaStream{ContentType: "image/png"}, nil)

	stream, err := uc.OpenMedia(ctx, 5)
	require.NoError(t, err)
	require.Equal(t, "image/png", stream.ContentType)
}

func TestImageTextSaveNormalisesTheResult(t *testing.T) {
	t.Parallel()

	uc, m := imageTextUseCase(t)
	ctx := context.Background()

	m.images.EXPECT().GetByID(ctx, 5).Return(picture(5), nil)
	m.texts.EXPECT().Save(ctx, &entity.ImageText{
		ImageID: 5, Status: entity.ImageTextDone, Text: "哈哈", Engine: "rapidocr-ch",
	}).Return(true, nil)

	saved, err := uc.Save(ctx, 5, &entity.ImageText{Status: " DONE ", Text: " 哈哈 ", Engine: "rapidocr-ch"})
	require.NoError(t, err)
	require.True(t, saved)
}

func TestImageTextSaveRejectsABadStatus(t *testing.T) {
	t.Parallel()

	uc, m := imageTextUseCase(t)
	ctx := context.Background()

	m.images.EXPECT().GetByID(ctx, 6).Return(picture(6), nil)

	_, err := uc.Save(ctx, 6, &entity.ImageText{Status: "maybe"})
	require.ErrorIs(t, err, entity.ErrInvalidImageText)
}

// A query is folded like stored text, so spacing and case never matter, and
// a blank one never reaches the database.
func TestImageTextSearchNormalisesTheQuery(t *testing.T) {
	t.Parallel()

	uc, m := imageTextUseCase(t)
	ctx := context.Background()

	long := strings.Repeat("字", 400)
	m.texts.EXPECT().Search(ctx, "whenyou", 0, 50).
		Return([]entity.ImageTextHit{{ImageID: 1, AlbumID: 2, Text: long}}, 1, nil)

	hits, total, err := uc.Search(ctx, "  When  YOU ", -5, 50)
	require.NoError(t, err)
	require.Equal(t, 1, total)
	require.Less(t, len([]rune(hits[0].Text)), 400, "long text is clipped")

	hits, total, err = uc.Search(ctx, "   ", 0, 50)
	require.NoError(t, err)
	require.Zero(t, total)
	require.NotNil(t, hits)
}

func TestImageTextStatusCarriesTheLastRun(t *testing.T) {
	t.Parallel()

	uc, m := imageTextUseCase(t)
	ctx := context.Background()

	m.texts.EXPECT().Status(ctx).Return(entity.ImageTextStatus{Images: 10, Pending: 4}, nil)
	m.runs.EXPECT().List(ctx, repo.TaskRunListQuery{Source: entity.TaskRunSourceImageText}, 0, 1).
		Return([]entity.TaskRun{{ID: 9, Source: entity.TaskRunSourceImageText}}, nil)

	got, err := uc.Status(ctx)
	require.NoError(t, err)
	require.Equal(t, 4, got.Pending)
	require.NotNil(t, got.LastRun)
	require.Equal(t, int64(9), got.LastRun.ID)
}

// A correction is stored, marked edited by the repository, and audited; an
// audit failure does not undo it.
func TestImageTextCorrectAudits(t *testing.T) {
	t.Parallel()

	uc, m := imageTextUseCase(t)
	ctx := context.Background()

	m.images.EXPECT().GetByID(ctx, 5).Return(picture(5), nil)
	m.texts.EXPECT().SaveEdited(ctx, 5, "正確的字").
		Return(entity.ImageText{ImageID: 5, Text: "正確的字", Edited: true}, nil)
	m.audit.EXPECT().Insert(ctx, gomock.Any()).DoAndReturn(func(_ context.Context, log entity.AdminAuditLog) error {
		require.Equal(t, "image_text.edit", log.Action)
		require.Equal(t, "5", log.TargetID)
		require.Equal(t, "aaron", log.Actor)

		return errAuditDown
	})

	got, err := uc.Correct(ctx, "aaron", 5, "  正確的字 ")
	require.NoError(t, err)
	require.True(t, got.Edited)
}

func TestImageTextResetAuditsTheScope(t *testing.T) {
	t.Parallel()

	uc, m := imageTextUseCase(t)
	ctx := context.Background()

	m.texts.EXPECT().Reset(ctx, true).Return(int64(3), nil)
	m.audit.EXPECT().Insert(ctx, gomock.Any()).DoAndReturn(func(_ context.Context, log entity.AdminAuditLog) error {
		require.Equal(t, "image_text.reset", log.Action)
		require.Equal(t, "failed", log.Metadata["scope"])

		return nil
	})

	n, err := uc.Reset(ctx, "", true)
	require.NoError(t, err)
	require.Equal(t, int64(3), n)
}

// The Images page's batch action reads just the selected pictures again, and
// the audit log names them.
func TestImageTextResetImages(t *testing.T) {
	t.Parallel()

	uc, m := imageTextUseCase(t)
	ctx := context.Background()

	m.texts.EXPECT().ResetImages(ctx, []int{4, 9}).Return(int64(1), nil)
	m.audit.EXPECT().Insert(ctx, gomock.Any()).DoAndReturn(func(_ context.Context, log entity.AdminAuditLog) error {
		require.Equal(t, "image_text.reset", log.Action)
		require.Equal(t, "selected", log.Metadata["scope"])
		require.Equal(t, []int{4, 9}, log.Metadata["image_ids"])

		return nil
	})

	n, err := uc.ResetImages(ctx, "", []int{4, 9})
	require.NoError(t, err)
	require.Equal(t, int64(1), n)

	_, err = uc.ResetImages(ctx, "", nil)
	require.ErrorIs(t, err, entity.ErrInvalidImageText)
}
