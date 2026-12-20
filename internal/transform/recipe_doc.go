package transform

import (
	"fmt"
	"slices"
	"strings"
)

// RecipeSchemaDoc describes the recipe schema, as plain text, for recipes
// that apply to srcKind ("image", "video" or "audio"). It is generated from
// the same constants and registries that ValidateRecipe uses, so it stays in
// sync with validation. It is meant for language-model prompts.
func RecipeSchemaDoc(srcKind string) string {
	outKinds := recipeOutputKinds[srcKind]
	var b strings.Builder

	fmt.Fprintf(&b, "A recipe is a JSON object {\"version\": %d, \"steps\": [ ... ]}.\n", RecipeVersion)
	b.WriteString("Each step is an object with an \"op\" field and only that op's fields. ")
	b.WriteString("Each op may appear at most once. The \"encode\" step is required and must be last. ")
	b.WriteString("Omit fields you do not need; zero, empty and false values mean \"not set\".\n\n")

	fmt.Fprintf(&b, "The source asset is a %s. ", srcKind)
	fmt.Fprintf(&b, "The output kind is decided by the encode format and must be one of: %s.\n\n",
		strings.Join(outKinds, ", "))

	b.WriteString("Output formats (encode.format):\n")
	for _, f := range OutputFormats() {
		if !slices.Contains(outKinds, f.Kind) {
			continue
		}
		notes := []string{f.Kind}
		if f.Lossless {
			notes = append(notes, "lossless")
		}
		if f.Kind == FormatKindImage && f.SupportsQuality {
			notes = append(notes, "supports quality")
		}
		fmt.Fprintf(&b, "- %q (%s)\n", f.ID, strings.Join(notes, ", "))
	}

	b.WriteString("\nOps:\n")
	for _, op := range []string{RecipeOpTrim, RecipeOpFit, RecipeOpWatermark, RecipeOpAudio, RecipeOpEncode} {
		kinds := recipeOpKinds[op]
		if !slices.ContainsFunc(outKinds, func(k string) bool { return slices.Contains(kinds, k) }) {
			continue
		}
		fmt.Fprintf(&b, "- %q (for %s output): %s\n", op, strings.Join(kinds, "/"), recipeOpDoc(op))
	}

	if srcKind == FormatKindVideo {
		b.WriteString("\nCommon video frame sizes (use fit mode \"pad\" for exact frames):\n")
		for _, p := range VideoResolutionPresets() {
			if p.Width > 0 {
				fmt.Fprintf(&b, "- %s: %dx%d\n", p.ID, p.Width, p.Height)
			} else {
				fmt.Fprintf(&b, "- %s: %d pixels high (fit contain with height only)\n", p.ID, p.Height)
			}
		}
	}
	return b.String()
}

func recipeOpDoc(op string) string {
	switch op {
	case RecipeOpFit:
		return fmt.Sprintf(
			"resize. Fields: mode (%q: scale down to fit inside width×height keeping aspect, never upscales, "+
				"width or height may be omitted; %q: fill exactly width×height, cropping the overflow from the center; "+
				"%q: fit inside exactly width×height and fill the rest with background), "+
				"width and height (pixels, 1-%d; cover and pad need both), "+
				"background (pad only, \"#RRGGBB\", default %q).",
			FitContain, FitCover, FitPad, recipeMaxDimension, recipeDefaultPadding)
	case RecipeOpTrim:
		return fmt.Sprintf(
			"keep part of the timeline. Fields: start and duration in seconds (0-%d); "+
				"at least one must be set; omit duration to keep everything after start.",
			recipeMaxSeconds)
	case RecipeOpWatermark:
		return fmt.Sprintf(
			"overlay the workspace watermark image. Fields: opacity (0-1, default %.1f). "+
				"The image itself is chosen by the workspace; never set watermark_asset_id.",
			recipeDefaultOpacity)
	case RecipeOpAudio:
		return fmt.Sprintf(
			"audio processing. Fields: strip (true removes the audio track; video output only; "+
				"cannot be combined with the other audio fields), mono (true downmixes to mono), "+
				"bitrate (one of %s; not for lossless formats), "+
				"loudness_lufs (normalize loudness, %d to %d, e.g. -16 for podcasts, -14 for streaming). "+
				"At least one field must be set.",
			strings.Join(allowedAudioBitrates, ", "), MinLUFS, MaxLUFS)
	case RecipeOpEncode:
		return fmt.Sprintf(
			"required, last. Fields: format (see list), quality (1-100, image formats that support quality only; "+
				"default %d).",
			recipeDefaultQuality)
	default:
		return ""
	}
}
