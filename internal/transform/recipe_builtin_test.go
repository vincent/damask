package transform

import (
	"strings"
	"testing"
)

func TestBuiltinRecipes(t *testing.T) {
	builtins := BuiltinRecipes()
	if len(builtins) != len(videoResolutionPresets) {
		t.Fatalf("got %d built-ins, want one per preset (%d)", len(builtins), len(videoResolutionPresets))
	}
	seen := map[string]bool{}
	byID := map[string]BuiltinRecipe{}
	for _, b := range builtins {
		if !strings.HasPrefix(b.ID, BuiltinRecipeIDPrefix) || seen[b.ID] {
			t.Fatalf("bad or duplicate id %q", b.ID)
		}
		seen[b.ID] = true
		byID[b.ID] = b
		if b.Name == "" || b.Description == "" || b.SourceKind != FormatKindVideo {
			t.Errorf("incomplete built-in: %+v", b)
		}
		// Must already be canonical: normalizing again changes nothing.
		again, err := NormalizeRecipeForKind(b.Recipe, b.SourceKind)
		if err != nil {
			t.Fatalf("%s invalid: %v", b.ID, err)
		}
		if len(again.Steps) != len(b.Recipe.Steps) || again.Steps[0] != b.Recipe.Steps[0] {
			t.Errorf("%s is not canonical", b.ID)
		}
	}

	tiktok, _ := byID["builtin:tiktok"].Recipe.Step(RecipeOpFit)
	if tiktok.Mode != FitPad || tiktok.Width != 1080 || tiktok.Height != 1920 {
		t.Errorf("tiktok fit = %+v, want pad 1080x1920", tiktok)
	}
	hd, _ := byID["builtin:1080p"].Recipe.Step(RecipeOpFit)
	if hd.Mode != FitContain || hd.Width != 0 || hd.Height != 1080 {
		t.Errorf("1080p fit = %+v, want contain height 1080", hd)
	}
	if enc, _ := byID["builtin:facebook"].Recipe.EncodeStep(); enc.Format != FormatMP4 {
		t.Errorf("facebook encodes %q, want mp4", enc.Format)
	}
}

func TestNormalizeRecipeForKind_RejectsUnknownKind(t *testing.T) {
	r := Recipe{Version: RecipeVersion, Steps: []RecipeStep{{Op: RecipeOpEncode, Format: FormatPNG}}}
	if _, err := NormalizeRecipeForKind(
		r,
		"document",
	); err == nil ||
		!strings.Contains(err.Error(), "unsupported_source") {
		t.Fatalf("got %v, want unsupported_source", err)
	}
}
