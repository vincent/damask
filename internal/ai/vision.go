package ai

import "slices"

// DefaultVisionModel is the OpenRouter model used for AI image description
// when the user does not specify one.
const DefaultVisionModel = "google/gemini-2.5-flash-lite"

// DefaultImageDescriptionPrompt is the prompt used when the user does not
// provide a custom one.
const DefaultImageDescriptionPrompt = "Describe this image in detail, including its subject, composition, colors, and any visible text. Be thorough."

// MaxImageDescriptionPromptLen caps user-supplied prompt length to bound
// cost and avoid blowing past the model's context window.
const MaxImageDescriptionPromptLen = 2000

// MaxDescribeImageBytes caps the source image size read into memory and
// base64-encoded for the vision API request.
const MaxDescribeImageBytes = 50 * 1024 * 1024

// VisionModel is a curated OpenRouter vision model for display in the UI.
type VisionModel struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// CuratedVisionModels is the model list shown in the AI description form.
// Ordered by quality/cost tradeoff.
//
//nolint:gochecknoglobals // intentional package-level list; read-only after init
var CuratedVisionModels = []VisionModel{
	{ID: DefaultVisionModel, Name: "Gemini 2.5 Flash Lite (Google)"},
	{ID: "google/gemini-3.1-flash-lite-image", Name: "Gemini 3.1 Flash Lite Image (Google)"},
	{ID: "openai/gpt-image-2.6-flare:batch", Name: "GPT Image 2.6 Sunburst (OpenAI)"},
	{ID: "meta/muse-image-2", Name: "Muse Image 2 (Meta)"},
}

// retiredVisionModels were curated before and may still be saved in workflow
// node configs or sent by older clients. They resolve to DefaultVisionModel.
//
//nolint:gochecknoglobals // intentional package-level list; read-only after init
var retiredVisionModels = []string{
	"google/gemini-2.5-flash",
	"google/gemini-2.5-pro",
	"openai/gpt-4o-mini",
	"openai/gpt-4o",
	"anthropic/claude-haiku-4.5",
	"anthropic/claude-sonnet-4.6",
	"meta-llama/llama-3.2-11b-vision-instruct",
}

// ResolveVisionModel returns the model to call for a requested ID: empty and
// retired IDs resolve to DefaultVisionModel, curated IDs to themselves.
// ok is false for any other ID.
func ResolveVisionModel(id string) (model string, ok bool) {
	if id == "" || slices.Contains(retiredVisionModels, id) {
		return DefaultVisionModel, true
	}
	for _, m := range CuratedVisionModels {
		if m.ID == id {
			return id, true
		}
	}
	return "", false
}
