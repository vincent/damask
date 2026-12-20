package transform

import "fmt"

// BuiltinRecipeIDPrefix marks recipe IDs that come from BuiltinRecipes rather
// than the database. Built-in recipes are read-only.
const BuiltinRecipeIDPrefix = "builtin:"

// BuiltinRecipe is a read-only recipe shipped with the server.
type BuiltinRecipe struct {
	ID          string
	Name        string
	Description string
	SourceKind  string
	Recipe      Recipe
}

// builtinPresetNames are the display names of the video resolution presets.
// Presets missing here (1080p, 720p, 480p) are displayed by their ID.
var builtinPresetNames = map[string]string{
	"tiktok":           "TikTok",
	"instagram":        "Instagram",
	"youtube_shorts":   "YouTube Shorts",
	"youtube_standard": "YouTube Standard",
	"linkedin":         "LinkedIn",
	"facebook":         "Facebook",
}

// BuiltinRecipes returns the read-only recipes shipped with the server: one
// MP4 recipe per video resolution preset, in preset display order.
//
// Fixed-frame presets pad to the exact frame. Height presets scale down to
// that height (fit contain); unlike the legacy video_transcode resolution
// option, a recipe never upscales a smaller source.
func BuiltinRecipes() []BuiltinRecipe {
	out := make([]BuiltinRecipe, 0, len(videoResolutionPresets))
	for _, p := range videoResolutionPresets {
		fit := RecipeStep{Op: RecipeOpFit, Mode: FitPad, Width: p.Width, Height: p.Height}
		desc := fmt.Sprintf("Fit inside %d×%d and pad the rest, as MP4.", p.Width, p.Height)
		if p.Width == 0 {
			fit = RecipeStep{Op: RecipeOpFit, Mode: FitContain, Height: p.Height}
			desc = fmt.Sprintf("Scale down to %d pixels high, keeping the aspect ratio, as MP4.", p.Height)
		}
		r, err := NormalizeRecipeForKind(Recipe{
			Version: RecipeVersion,
			Steps:   []RecipeStep{fit, {Op: RecipeOpEncode, Format: FormatMP4}},
		}, FormatKindVideo)
		if err != nil {
			panic(fmt.Sprintf("builtin recipe %q is invalid: %v", p.ID, err)) // programmer error, caught by tests
		}
		out = append(out, BuiltinRecipe{
			ID:          BuiltinRecipeIDPrefix + p.ID,
			Name:        builtinPresetName(p.ID),
			Description: desc,
			SourceKind:  FormatKindVideo,
			Recipe:      r,
		})
	}
	return out
}

func builtinPresetName(id string) string {
	if name, ok := builtinPresetNames[id]; ok {
		return name
	}
	return id
}
