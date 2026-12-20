package transform

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strings"
)

// RecipeVersion is the only recipe schema version understood by this server.
const RecipeVersion = 1

// Recipe step ops.
const (
	RecipeOpFit       = "fit"
	RecipeOpTrim      = "trim"
	RecipeOpWatermark = "watermark"
	RecipeOpAudio     = "audio"
	RecipeOpEncode    = "encode"
)

// Fit modes.
const (
	FitContain = "contain" // scale down to fit inside W×H, keep aspect, never upscale
	FitCover   = "cover"   // scale to fill W×H, keep aspect, crop the overflow (centered)
	FitPad     = "pad"     // scale to fit inside W×H, keep aspect, pad to exactly W×H
)

// Recipe limits.
const (
	recipeMaxDimension   = 8192
	recipeMaxSeconds     = 24 * 60 * 60
	recipeDefaultQuality = 85
	recipeDefaultOpacity = 0.5
	recipeDefaultPadding = "#000000"
)

var recipeColorRe = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

// Recipe is a declarative, versioned list of transform steps. It is stored
// as the params of a "recipe" variant and compiled to in-memory image ops or
// to a single ffmpeg invocation.
//
// Rules (enforced by ValidateRecipe):
//   - each op appears at most once, and "encode" must be the last step;
//   - the encode format decides the output kind (image, video or audio), which
//     must be reachable from the source kind (image→image, video→video,
//     video→audio, audio→audio);
//   - ops must apply to the output kind: fit/watermark need a visual output,
//     trim/audio need a timed (video or audio) output.
type Recipe struct {
	Version int          `json:"version"`
	Steps   []RecipeStep `json:"steps"`
}

// RecipeStep is one step of a Recipe. Only the fields of its Op may be set.
type RecipeStep struct {
	Op string `json:"op"`

	// fit
	Mode       string `json:"mode,omitempty"`
	Width      int    `json:"width,omitempty"`
	Height     int    `json:"height,omitempty"`
	Background string `json:"background,omitempty"` // pad color, #RRGGBB

	// trim (seconds)
	Start    float64 `json:"start,omitempty"`
	Duration float64 `json:"duration,omitempty"`

	// watermark — the asset is resolved server-side from the workspace
	// watermark system tag; client-supplied IDs are overwritten.
	Opacity          float64 `json:"opacity,omitempty"`
	WatermarkAssetID string  `json:"watermark_asset_id,omitempty"`

	// audio
	Strip        bool    `json:"strip,omitempty"`
	Mono         bool    `json:"mono,omitempty"`
	Bitrate      string  `json:"bitrate,omitempty"`
	LoudnessLUFS float64 `json:"loudness_lufs,omitempty"`

	// encode
	Format  string `json:"format,omitempty"`
	Quality int    `json:"quality,omitempty"`
}

// RecipeError is a validation failure. Code is a stable machine-readable
// reason; Field points at the offending value (e.g. "steps[1].width").
type RecipeError struct {
	Field string
	Code  string
}

func (e *RecipeError) Error() string {
	if e.Field == "" {
		return "invalid_recipe: " + e.Code
	}
	return fmt.Sprintf("invalid_recipe: %s: %s", e.Field, e.Code)
}

func recipeErr(field, code string) error { return &RecipeError{Field: field, Code: code} }

// ParseRecipe decodes raw recipe JSON, rejecting unknown fields.
func ParseRecipe(raw []byte) (Recipe, error) {
	var r Recipe
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&r); err != nil {
		return Recipe{}, recipeErr("", "malformed")
	}
	return r, nil
}

// EncodeStep returns the recipe's encode step (the last step once validated).
func (r Recipe) EncodeStep() (RecipeStep, bool) {
	if len(r.Steps) == 0 || r.Steps[len(r.Steps)-1].Op != RecipeOpEncode {
		return RecipeStep{}, false
	}
	return r.Steps[len(r.Steps)-1], true
}

// Step returns the first step with the given op.
func (r Recipe) Step(op string) (RecipeStep, bool) {
	for _, s := range r.Steps {
		if s.Op == op {
			return s, true
		}
	}
	return RecipeStep{}, false
}

// OutputFormat returns the registry entry of the recipe's output format.
func (r Recipe) OutputFormat() (OutputFormat, bool) {
	enc, ok := r.EncodeStep()
	if !ok {
		return OutputFormat{}, false
	}
	return LookupFormat(enc.Format)
}

// SourceKind maps a MIME type to a recipe source kind ("" if unsupported).
func SourceKind(mimeType string) string {
	switch {
	case IsImageMime(mimeType):
		return FormatKindImage
	case IsVideoMime(mimeType):
		return FormatKindVideo
	case IsAudioMime(mimeType):
		return FormatKindAudio
	default:
		return ""
	}
}

// recipeOutputKinds lists the output kinds each source kind can produce.
var recipeOutputKinds = map[string][]string{
	FormatKindImage: {FormatKindImage},
	FormatKindVideo: {FormatKindVideo, FormatKindAudio},
	FormatKindAudio: {FormatKindAudio},
}

// recipeOpKinds lists the output kinds each op applies to.
var recipeOpKinds = map[string][]string{
	RecipeOpFit:       {FormatKindImage, FormatKindVideo},
	RecipeOpWatermark: {FormatKindImage, FormatKindVideo},
	RecipeOpTrim:      {FormatKindVideo, FormatKindAudio},
	RecipeOpAudio:     {FormatKindVideo, FormatKindAudio},
	RecipeOpEncode:    {FormatKindImage, FormatKindVideo, FormatKindAudio},
}

// NormalizeRecipe validates r against the source MIME type and returns it
// with defaults filled in and format IDs canonicalized. The result is the
// canonical form stored as variant params.
func NormalizeRecipe(r Recipe, sourceMime string) (Recipe, error) {
	return NormalizeRecipeForKind(r, SourceKind(sourceMime))
}

// NormalizeRecipeForKind is NormalizeRecipe for a source kind (image, video
// or audio) rather than a concrete MIME type. Saved recipes are validated
// this way, since they are not tied to one asset.
func NormalizeRecipeForKind(r Recipe, srcKind string) (Recipe, error) {
	if r.Version != RecipeVersion {
		return Recipe{}, recipeErr("version", "unsupported_version")
	}
	if _, ok := recipeOutputKinds[srcKind]; !ok {
		return Recipe{}, recipeErr("", "unsupported_source")
	}
	if len(r.Steps) == 0 {
		return Recipe{}, recipeErr("steps", "required")
	}
	last := len(r.Steps) - 1
	if r.Steps[last].Op != RecipeOpEncode {
		return Recipe{}, recipeErr(fmt.Sprintf("steps[%d].op", last), "encode_must_be_last")
	}
	format, ok := LookupFormat(r.Steps[last].Format)
	if !ok {
		return Recipe{}, recipeErr(fmt.Sprintf("steps[%d].format", last), "invalid_format")
	}
	if !slices.Contains(recipeOutputKinds[srcKind], format.Kind) {
		return Recipe{}, recipeErr(fmt.Sprintf("steps[%d].format", last), "incompatible_format")
	}

	out := Recipe{Version: RecipeVersion, Steps: make([]RecipeStep, 0, len(r.Steps))}
	seen := map[string]bool{}
	for i, s := range r.Steps {
		field := fmt.Sprintf("steps[%d]", i)
		kinds, known := recipeOpKinds[s.Op]
		if !known {
			return Recipe{}, recipeErr(field+".op", "unknown_op")
		}
		if seen[s.Op] {
			return Recipe{}, recipeErr(field+".op", "duplicate_op")
		}
		seen[s.Op] = true
		if !slices.Contains(kinds, format.Kind) {
			return Recipe{}, recipeErr(field+".op", "op_not_supported_for_output")
		}
		ns, err := normalizeStep(s, field, format)
		if err != nil {
			return Recipe{}, err
		}
		out.Steps = append(out.Steps, ns)
	}
	return out, nil
}

// normalizeStep validates one step and returns it with defaults applied.
// It rebuilds the step from the op's own fields so stray fields are caught.
func normalizeStep(s RecipeStep, field string, format OutputFormat) (RecipeStep, error) {
	var ns RecipeStep
	var err error
	switch s.Op {
	case RecipeOpFit:
		ns, err = normalizeFit(s, field)
	case RecipeOpTrim:
		ns, err = normalizeTrim(s, field)
	case RecipeOpWatermark:
		ns, err = normalizeWatermark(s, field)
	case RecipeOpAudio:
		ns, err = normalizeAudioStep(s, field, format)
	case RecipeOpEncode:
		ns, err = normalizeEncode(s, field, format)
	}
	if err != nil {
		return RecipeStep{}, err
	}
	if stray := strayFields(s, ns); stray != "" {
		return RecipeStep{}, recipeErr(field+"."+stray, "field_not_allowed")
	}
	return ns, nil
}

func normalizeFit(s RecipeStep, field string) (RecipeStep, error) {
	ns := RecipeStep{Op: s.Op, Mode: s.Mode, Width: s.Width, Height: s.Height, Background: s.Background}
	if ns.Mode == "" {
		ns.Mode = FitContain
	}
	if ns.Width < 0 || ns.Width > recipeMaxDimension {
		return ns, recipeErr(field+".width", "out_of_range")
	}
	if ns.Height < 0 || ns.Height > recipeMaxDimension {
		return ns, recipeErr(field+".height", "out_of_range")
	}
	switch ns.Mode {
	case FitContain:
		if ns.Width == 0 && ns.Height == 0 {
			return ns, recipeErr(field+".width", "required")
		}
	case FitCover, FitPad:
		if ns.Width == 0 {
			return ns, recipeErr(field+".width", "required")
		}
		if ns.Height == 0 {
			return ns, recipeErr(field+".height", "required")
		}
	default:
		return ns, recipeErr(field+".mode", "invalid_mode")
	}
	return normalizeFitBackground(ns, field)
}

// normalizeFitBackground validates the pad color: required (defaulted) for
// pad, forbidden for the other modes.
func normalizeFitBackground(ns RecipeStep, field string) (RecipeStep, error) {
	if ns.Mode != FitPad {
		if ns.Background != "" {
			return ns, recipeErr(field+".background", "field_not_allowed")
		}
		return ns, nil
	}
	if ns.Background == "" {
		ns.Background = recipeDefaultPadding
	}
	if !recipeColorRe.MatchString(ns.Background) {
		return ns, recipeErr(field+".background", "invalid_color")
	}
	ns.Background = strings.ToLower(ns.Background)
	return ns, nil
}

func normalizeTrim(s RecipeStep, field string) (RecipeStep, error) {
	ns := RecipeStep{Op: s.Op, Start: s.Start, Duration: s.Duration}
	if ns.Start < 0 || ns.Start > recipeMaxSeconds || math.IsNaN(ns.Start) {
		return ns, recipeErr(field+".start", "out_of_range")
	}
	if ns.Duration < 0 || ns.Duration > recipeMaxSeconds || math.IsNaN(ns.Duration) {
		return ns, recipeErr(field+".duration", "out_of_range")
	}
	if ns.Start == 0 && ns.Duration == 0 {
		return ns, recipeErr(field+".duration", "required")
	}
	return ns, nil
}

func normalizeWatermark(s RecipeStep, field string) (RecipeStep, error) {
	ns := RecipeStep{Op: s.Op, Opacity: s.Opacity, WatermarkAssetID: s.WatermarkAssetID}
	if ns.Opacity == 0 {
		ns.Opacity = recipeDefaultOpacity
	}
	if ns.Opacity < 0 || ns.Opacity > 1 || math.IsNaN(ns.Opacity) {
		return ns, recipeErr(field+".opacity", "out_of_range")
	}
	return ns, nil
}

func normalizeAudioStep(s RecipeStep, field string, format OutputFormat) (RecipeStep, error) {
	ns := RecipeStep{Op: s.Op, Strip: s.Strip, Mono: s.Mono, Bitrate: s.Bitrate, LoudnessLUFS: s.LoudnessLUFS}
	if ns.Strip {
		if format.Kind != FormatKindVideo {
			return ns, recipeErr(field+".strip", "field_not_allowed")
		}
		if ns.Mono || ns.Bitrate != "" || ns.LoudnessLUFS != 0 {
			return ns, recipeErr(field+".strip", "conflicts_with_audio_options")
		}
		return ns, nil
	}
	if ns.Bitrate != "" {
		if !IsAllowedAudioBitrate(ns.Bitrate) {
			return ns, recipeErr(field+".bitrate", "invalid_bitrate")
		}
		if format.Lossless {
			return ns, recipeErr(field+".bitrate", "not_supported_for_lossless")
		}
	}
	if ns.LoudnessLUFS != 0 && (ns.LoudnessLUFS < MinLUFS || ns.LoudnessLUFS > MaxLUFS || math.IsNaN(ns.LoudnessLUFS)) {
		return ns, recipeErr(field+".loudness_lufs", "out_of_range")
	}
	if !ns.Mono && ns.Bitrate == "" && ns.LoudnessLUFS == 0 {
		return ns, recipeErr(field, "empty_step")
	}
	return ns, nil
}

func normalizeEncode(s RecipeStep, field string, format OutputFormat) (RecipeStep, error) {
	ns := RecipeStep{Op: s.Op, Format: format.ID, Quality: s.Quality}
	imageQuality := format.Kind == FormatKindImage && format.SupportsQuality
	switch {
	case ns.Quality == 0 && imageQuality:
		ns.Quality = recipeDefaultQuality
	case ns.Quality != 0 && !imageQuality:
		return ns, recipeErr(field+".quality", "not_supported_for_format")
	case ns.Quality < 0 || ns.Quality > 100:
		return ns, recipeErr(field+".quality", "out_of_range")
	}
	return ns, nil
}

// strayFields returns the JSON name of the first field set on s that the
// normalized step ns does not carry, i.e. a field that belongs to another op.
func strayFields(s, ns RecipeStep) string {
	checks := []struct {
		name string
		set  bool
		kept bool
	}{
		{"mode", s.Mode != "", ns.Mode != ""},
		{"width", s.Width != 0, ns.Width != 0},
		{"height", s.Height != 0, ns.Height != 0},
		{"background", s.Background != "", ns.Background != ""},
		{"start", s.Start != 0, ns.Start != 0},
		{"duration", s.Duration != 0, ns.Duration != 0},
		{"opacity", s.Opacity != 0, ns.Opacity != 0},
		{"watermark_asset_id", s.WatermarkAssetID != "", ns.Op == RecipeOpWatermark},
		{"strip", s.Strip, ns.Strip},
		{"mono", s.Mono, ns.Mono},
		{"bitrate", s.Bitrate != "", ns.Bitrate != ""},
		{"loudness_lufs", s.LoudnessLUFS != 0, ns.LoudnessLUFS != 0},
		{"format", s.Format != "", ns.Format != ""},
		{"quality", s.Quality != 0, ns.Quality != 0},
	}
	for _, c := range checks {
		if c.set && !c.kept {
			return c.name
		}
	}
	return ""
}

// fitGeometry describes how a fit step maps a W×H source to its output:
// scale the source to ScaleW×ScaleH, then either crop a W×H window at
// (CropX, CropY) (cover) or place it at (PadX, PadY) on an OutW×OutH canvas
// (pad). For contain, the output is the scaled frame.
type fitGeometry struct {
	ScaleW, ScaleH int
	CropX, CropY   int
	PadX, PadY     int
	OutW, OutH     int
	Crop, Pad      bool
}

// planFit computes the fit geometry for a srcW×srcH source. It is shared by
// the image and video compilers so both follow the same rules.
func planFit(srcW, srcH int, s RecipeStep) fitGeometry {
	sw, sh := float64(srcW), float64(srcH)
	switch s.Mode {
	case FitCover:
		ratio := math.Max(float64(s.Width)/sw, float64(s.Height)/sh)
		g := fitGeometry{
			ScaleW: max(s.Width, int(math.Ceil(sw*ratio))),
			ScaleH: max(s.Height, int(math.Ceil(sh*ratio))),
			OutW:   s.Width,
			OutH:   s.Height,
			Crop:   true,
		}
		g.CropX = (g.ScaleW - s.Width) / 2  //nolint:mnd // center
		g.CropY = (g.ScaleH - s.Height) / 2 //nolint:mnd // center
		return g
	case FitPad:
		ratio := math.Min(float64(s.Width)/sw, float64(s.Height)/sh)
		g := fitGeometry{
			ScaleW: clampDim(int(math.Round(sw*ratio)), s.Width),
			ScaleH: clampDim(int(math.Round(sh*ratio)), s.Height),
			OutW:   s.Width,
			OutH:   s.Height,
			Pad:    true,
		}
		g.PadX = (s.Width - g.ScaleW) / 2  //nolint:mnd // center
		g.PadY = (s.Height - g.ScaleH) / 2 //nolint:mnd // center
		return g
	default: // contain
		ratio := 1.0
		if s.Width > 0 {
			ratio = math.Min(ratio, float64(s.Width)/sw)
		}
		if s.Height > 0 {
			ratio = math.Min(ratio, float64(s.Height)/sh)
		}
		w := max(1, int(math.Round(sw*ratio)))
		h := max(1, int(math.Round(sh*ratio)))
		return fitGeometry{ScaleW: w, ScaleH: h, OutW: w, OutH: h}
	}
}

func clampDim(v, limit int) int {
	return min(max(v, 1), limit)
}
