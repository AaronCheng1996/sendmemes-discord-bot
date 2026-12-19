package usecase_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
	annotationsuc "github.com/AaronCheng1996/sendmemes-discord-bot/internal/usecase/annotations"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

// A worker may annotate a live file from a managed source, picture or video,
// and nothing else; what it sends is checked before it is stored.
func TestAnnotationsSave(t *testing.T) {
	t.Parallel()

	ctl := gomock.NewController(t)
	repo := NewMockAnnotationsRepo(ctl)
	images := NewMockImagesRepo(ctl)
	uc := annotationsuc.New(repo, images, NewMockMediaSource(ctl), nil)
	ctx := context.Background()
	gone := time.Now()

	images.EXPECT().GetByID(ctx, 1).Return(entity.Image{ID: 1, Kind: entity.MediaKindVideo, Source: entity.MediaSourcePCloud}, nil).Times(2)
	images.EXPECT().GetByID(ctx, 2).Return(entity.Image{ID: 2, Source: entity.MediaSourcePCloud, DeletedAt: &gone}, nil)
	images.EXPECT().GetByID(ctx, 3).Return(entity.Image{ID: 3, Source: "url"}, nil)
	images.EXPECT().GetByID(ctx, 4).Return(entity.Image{}, errors.New("no rows"))

	repo.EXPECT().Save(ctx, gomock.Any()).DoAndReturn(func(_ context.Context, a *entity.Annotation) error {
		require.Equal(t, 1, a.ImageID)
		require.Equal(t, "tags", a.Kind)
		require.JSONEq(t, `{"tags":["cat"]}`, string(a.Data))

		return nil
	})

	require.NoError(t, uc.Save(ctx, 1, &entity.Annotation{Kind: "Tags", Status: "done", Data: json.RawMessage(`{"tags":["cat"]}`)}))
	require.ErrorIs(t, uc.Save(ctx, 1, &entity.Annotation{Kind: "tags", Status: "done", Data: json.RawMessage(`[]`)}), entity.ErrInvalidAnnotation)

	for _, id := range []int{2, 3, 4} {
		require.ErrorIs(t, uc.Save(ctx, id, &entity.Annotation{Kind: "tags", Status: "done"}), entity.ErrAnnotationNotFound, "image %d", id)
	}
}

// A worker names its kind and its media; a batch is capped.
func TestAnnotationsPending(t *testing.T) {
	t.Parallel()

	ctl := gomock.NewController(t)
	repo := NewMockAnnotationsRepo(ctl)
	uc := annotationsuc.New(repo, NewMockImagesRepo(ctl), NewMockMediaSource(ctl), nil)
	ctx := context.Background()

	repo.EXPECT().Pending(ctx, "tags", []string{entity.MediaKindImage}, 1).Return(nil, 0, nil)
	repo.EXPECT().Pending(ctx, "tags", []string{entity.MediaKindImage, entity.MediaKindVideo}, 500).Return(nil, 0, nil)

	_, _, err := uc.Pending(ctx, "tags", "", 0)
	require.NoError(t, err)
	_, _, err = uc.Pending(ctx, "tags", "all", 10000)
	require.NoError(t, err)

	_, _, err = uc.Pending(ctx, "tags", "audio", 10)
	require.ErrorIs(t, err, entity.ErrInvalidAnnotation)
	_, _, err = uc.Pending(ctx, "../etc", "", 10)
	require.ErrorIs(t, err, entity.ErrInvalidAnnotation)
}
