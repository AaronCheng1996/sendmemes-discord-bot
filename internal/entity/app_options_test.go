package entity_test

import (
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
)

func TestAppOptionsApplyPatch(t *testing.T) {
	t.Parallel()

	base := entity.AppOptions{RatingEmojis: []string{"👍"}}

	got, err := base.ApplyPatch(json.RawMessage(`{"rating_emojis":[" ❤️ ","pepe","❤️",""]}`))
	if err != nil {
		t.Fatalf("ApplyPatch: %v", err)
	}
	if want := []string{"❤️", "pepe"}; !slices.Equal(got.RatingEmojis, want) {
		t.Errorf("RatingEmojis = %q, want %q", got.RatingEmojis, want)
	}
	if !slices.Equal(base.RatingEmojis, []string{"👍"}) {
		t.Errorf("the receiver changed: %q", base.RatingEmojis)
	}

	if same, err := base.ApplyPatch(nil); err != nil || !slices.Equal(same.RatingEmojis, base.RatingEmojis) {
		t.Errorf("an empty patch should change nothing, got %q, %v", same.RatingEmojis, err)
	}

	for name, patch := range map[string]string{
		"unknown key": `{"rating_emoji":["x"]}`,
		"wrong type":  `{"rating_emojis":"x"}`,
		"too many":    `{"rating_emojis":["1","2","3","4","5","6","7","8","9","10","11","12","13","14","15","16","17","18","19","20","21"]}`,
	} {
		if _, err := base.ApplyPatch(json.RawMessage(patch)); !errors.Is(err, entity.ErrInvalidAppOptions) {
			t.Errorf("%s: err = %v, want ErrInvalidAppOptions", name, err)
		}
	}
}

func TestAppOptionsCountsAsRating(t *testing.T) {
	t.Parallel()

	if !(entity.AppOptions{}).CountsAsRating("🤔", "") {
		t.Error("with no list, every reaction should count")
	}

	o := entity.AppOptions{RatingEmojis: []string{"👍", "pepe", "blob:42"}}
	tests := []struct {
		name, emojiName, id string
		want                bool
	}{
		{"listed unicode", "👍", "", true},
		{"other unicode", "👎", "", false},
		{"custom by name", "pepe", "7", true},
		{"custom by name:id", "blob", "42", true},
		{"custom with another id", "blob", "43", false},
	}
	for _, tt := range tests {
		if got := o.CountsAsRating(tt.emojiName, tt.id); got != tt.want {
			t.Errorf("%s: CountsAsRating(%q, %q) = %v, want %v", tt.name, tt.emojiName, tt.id, got, tt.want)
		}
	}
}

func TestParseAppOptionsIgnoresUnknownKeys(t *testing.T) {
	t.Parallel()

	o, err := entity.ParseAppOptions(`{"rating_emojis":["👍"],"from_a_newer_build":1}`)
	if err != nil || !slices.Equal(o.RatingEmojis, []string{"👍"}) {
		t.Fatalf("ParseAppOptions = %+v, %v", o, err)
	}
	if o, err = entity.ParseAppOptions(""); err != nil || len(o.RatingEmojis) != 0 {
		t.Fatalf("empty input = %+v, %v", o, err)
	}
}
