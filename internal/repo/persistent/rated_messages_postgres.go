package persistent

import (
	"context"
	"errors"
	"fmt"

	"github.com/AaronCheng1996/sendmemes-discord-bot/pkg/postgres"
	"github.com/jackc/pgx/v5"
)

// RatedMessagesRepo stores which album each scheduled post shows.
type RatedMessagesRepo struct {
	*postgres.Postgres
}

// NewRatedMessagesRepo -.
func NewRatedMessagesRepo(pg *postgres.Postgres) *RatedMessagesRepo {
	return &RatedMessagesRepo{Postgres: pg}
}

// Track records that messageID shows albumID.
func (r *RatedMessagesRepo) Track(ctx context.Context, messageID string, albumID int) error {
	if _, err := r.Pool.Exec(ctx,
		`INSERT INTO rated_messages (message_id, album_id) VALUES ($1, $2) ON CONFLICT (message_id) DO NOTHING`,
		messageID, albumID); err != nil {
		return fmt.Errorf("RatedMessagesRepo - Track: %w", err)
	}

	return nil
}

// AlbumFor returns the album messageID shows.
func (r *RatedMessagesRepo) AlbumFor(ctx context.Context, messageID string) (albumID int, found bool, err error) {
	err = r.Pool.QueryRow(ctx, `SELECT album_id FROM rated_messages WHERE message_id = $1`, messageID).Scan(&albumID)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, fmt.Errorf("RatedMessagesRepo - AlbumFor: %w", err)
	}

	return albumID, true, nil
}
