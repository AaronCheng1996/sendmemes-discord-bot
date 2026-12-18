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

func TestAppOptionsViewerDisplays(t *testing.T) {
	t.Parallel()

	got, err := entity.AppOptions{}.ApplyPatch(json.RawMessage(
		`{"viewer_displays":[{"value":" Spread ","label":" Two pages "},{"value":"spread","label":"again"},{"value":"comic-x"}]}`))
	if err != nil {
		t.Fatalf("ApplyPatch: %v", err)
	}

	want := []entity.DisplaySpec{{Value: "spread", Label: "Two pages"}, {Value: "comic-x", Label: "comic-x"}}
	if !slices.Equal(got.ViewerDisplays, want) {
		t.Errorf("ViewerDisplays = %+v, want %+v", got.ViewerDisplays, want)
	}

	for name, patch := range map[string]string{
		"built in": `{"viewer_displays":[{"value":"grid"}]}`,
		"auto":     `{"viewer_displays":[{"value":""}]}`,
		"bad id":   `{"viewer_displays":[{"value":"two pages"}]}`,
	} {
		if _, err := got.ApplyPatch(json.RawMessage(patch)); !errors.Is(err, entity.ErrInvalidAppOptions) {
			t.Errorf("%s: err = %v, want ErrInvalidAppOptions", name, err)
		}
	}
}

func TestAppOptionsAttributesSchema(t *testing.T) {
	t.Parallel()

	base, err := entity.AppOptions{}.ApplyPatch(json.RawMessage(`{"album_attributes_schema":{ "type": "object", "properties": {"layout": {"enum": ["spread"]}} }}`))
	if err != nil {
		t.Fatalf("ApplyPatch: %v", err)
	}

	if want := `{"type":"object","properties":{"layout":{"enum":["spread"]}}}`; string(base.AlbumAttributesSchema) != want {
		t.Errorf("schema = %s, want %s", base.AlbumAttributesSchema, want)
	}

	// A patch that replaces it leaves the receiver as it was.
	before := string(base.AlbumAttributesSchema)
	if _, err := base.ApplyPatch(json.RawMessage(`{"album_attributes_schema":{"type":"object"}}`)); err != nil {
		t.Fatalf("replace: %v", err)
	}

	if string(base.AlbumAttributesSchema) != before {
		t.Errorf("the receiver changed to %s", base.AlbumAttributesSchema)
	}

	for _, clear := range []string{`null`, `{}`} {
		got, err := base.ApplyPatch(json.RawMessage(`{"album_attributes_schema":` + clear + `}`))
		if err != nil || got.AlbumAttributesSchema != nil {
			t.Errorf("%s: schema %s, err %v; want it cleared", clear, got.AlbumAttributesSchema, err)
		}
	}

	if _, err := base.ApplyPatch(json.RawMessage(`{"album_attributes_schema":["not","an","object"]}`)); !errors.Is(err, entity.ErrInvalidAppOptions) {
		t.Errorf("an array: err = %v, want ErrInvalidAppOptions", err)
	}

	stored, err := entity.ParseAppOptions(base.JSON())
	if err != nil || string(stored.AlbumAttributesSchema) != before {
		t.Errorf("round trip: %s, %v", stored.AlbumAttributesSchema, err)
	}
}

func TestAppOptionsSidecarFiles(t *testing.T) {
	t.Parallel()

	var unset entity.AppOptions
	if got := unset.Sidecars(); len(got) != 1 || got[0] != entity.AlbumManifestName {
		t.Errorf("unset = %v, want the default", got)
	}

	got, err := unset.ApplyPatch(json.RawMessage(`{"sidecar_files":[" *.txt ","album.json","*.txt",""]}`))
	if err != nil {
		t.Fatalf("ApplyPatch: %v", err)
	}

	if s := got.Sidecars(); len(s) != 2 || s[0] != "*.txt" || s[1] != "album.json" {
		t.Errorf("patterns = %v, want [*.txt album.json]", s)
	}

	none, err := got.ApplyPatch(json.RawMessage(`{"sidecar_files":[]}`))
	if err != nil || len(none.Sidecars()) != 0 {
		t.Errorf("an empty list = %v, %v; want no patterns", none.Sidecars(), err)
	}
}

func TestAppOptionsSidecarFilesAreNamePatterns(t *testing.T) {
	t.Parallel()

	var unset entity.AppOptions
	for _, bad := range []string{`["sub/album.json"]`, `["[unclosed"]`} {
		if _, err := unset.ApplyPatch(json.RawMessage(`{"sidecar_files":` + bad + `}`)); !errors.Is(err, entity.ErrInvalidAppOptions) {
			t.Errorf("%s: err = %v, want ErrInvalidAppOptions", bad, err)
		}
	}
}

func TestAppOptionsMergePaths(t *testing.T) {
	t.Parallel()

	got, err := entity.AppOptions{}.ApplyPatch(json.RawMessage(`{"album_merge_paths":[" /Media//Comics/Series/ ","media/comics/series",""]}`))
	if err != nil {
		t.Fatalf("ApplyPatch: %v", err)
	}

	if len(got.AlbumMergePaths) != 1 || got.AlbumMergePaths[0] != "Media/Comics/Series" {
		t.Errorf("paths = %v, want [Media/Comics/Series]", got.AlbumMergePaths)
	}

	if _, err := got.ApplyPatch(json.RawMessage(`{"album_merge_paths":["Media"]}`)); !errors.Is(err, entity.ErrInvalidAppOptions) {
		t.Errorf("the root alone: err = %v, want ErrInvalidAppOptions", err)
	}
}
