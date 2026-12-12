package repo

import (
	"time"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
)

// DigestQuery asks DigestRepo for one period of one rule's scope. The period
// is half-open, [Since, Until), so back-to-back digests never count a file
// twice.
type DigestQuery struct {
	Since  time.Time
	Until  time.Time
	Filter entity.AlbumPathFilter
	// ListLimit caps the new and updated album lists, TopLimit the top-rated
	// one. Zero or less falls back to the entity.Digest* defaults.
	ListLimit int
	TopLimit  int
}
