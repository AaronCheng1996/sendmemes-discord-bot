package entity_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
)

func TestAnnotationNormalize(t *testing.T) {
	t.Parallel()

	a := entity.Annotation{Kind: " Tags ", Status: "DONE", Data: json.RawMessage(`{ "tags": ["cat", "dog"] }`), Text: "  cat dog  ", Worker: " tagger "}
	if err := a.Normalize(); err != nil {
		t.Fatalf("Normalize: %v", err)
	}

	if a.Kind != "tags" || a.Status != entity.AnnotationDone || string(a.Data) != `{"tags":["cat","dog"]}` || a.Text != "cat dog" || a.Worker != "tagger" {
		t.Errorf("normalized = %+v", a)
	}

	if got := a.SearchText(); got != "catdog" {
		t.Errorf("SearchText = %q", got)
	}
}

func TestAnnotationNormalizeEmptyAndFailed(t *testing.T) {
	t.Parallel()

	failed := entity.Annotation{Kind: "tags", Status: "failed", Data: json.RawMessage(`{"x":1}`), Text: "x", Error: "timeout"}
	if err := failed.Normalize(); err != nil || string(failed.Data) != "{}" || failed.Text != "" || failed.Error != "timeout" {
		t.Errorf("a failure keeps nothing but its error: %+v, %v", failed, err)
	}

	empty := entity.Annotation{Kind: "nsfw", Status: "done"}
	if err := empty.Normalize(); err != nil || string(empty.Data) != "{}" {
		t.Errorf("no data is an empty object: %s, %v", empty.Data, err)
	}
}

func TestAnnotationNormalizeRefuses(t *testing.T) {
	t.Parallel()

	for name, a := range map[string]entity.Annotation{
		"a kind with a slash": {Kind: "a/b", Status: "done"},
		"no kind":             {Status: "done"},
		"an unknown status":   {Kind: "tags", Status: "maybe"},
		"data not an object":  {Kind: "tags", Status: "done", Data: json.RawMessage(`["cat"]`)},
		"data too large":      {Kind: "tags", Status: "done", Data: json.RawMessage(`{"x":"` + strings.Repeat("a", 70<<10) + `"}`)},
	} {
		if err := a.Normalize(); !errors.Is(err, entity.ErrInvalidAnnotation) {
			t.Errorf("%s: err = %v, want ErrInvalidAnnotation", name, err)
		}
	}
}
