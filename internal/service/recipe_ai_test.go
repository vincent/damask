package service_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"damask/server/internal/ai"
	"damask/server/internal/apperr"
	"damask/server/internal/repository/memory"
	"damask/server/internal/service"
	"damask/server/internal/transform"
)

// scriptedModel returns its answers in order and records each call.
type scriptedModel struct {
	answers []string
	err     error
	systems []string
	prompts []string
}

func (m *scriptedModel) GenerateJSON(_ context.Context, _, system, prompt string) (string, error) {
	m.systems = append(m.systems, system)
	m.prompts = append(m.prompts, prompt)
	if m.err != nil {
		return "", m.err
	}
	if len(m.prompts) > len(m.answers) {
		return "", errors.New("unexpected extra call")
	}
	return m.answers[len(m.prompts)-1], nil
}

func newGenSvc(m service.RecipeTextModel) service.RecipeService {
	return service.NewRecipeService(memory.NewRecipeRepo(), nil, m)
}

func generate(svc service.RecipeService, kind, prompt, current string) (*service.GeneratedRecipeDTO, error) {
	return svc.Generate(context.Background(), service.GenerateRecipeParams{
		WorkspaceID: "ws_1", SourceKind: kind, Prompt: prompt, Current: json.RawMessage(current),
	})
}

func TestRecipeGenerate_ReturnsCanonicalRecipe(t *testing.T) {
	m := &scriptedModel{answers: []string{"Here you go:\n```json\n" +
		`{"recipe":{"version":1,"steps":[{"op":"fit","mode":"cover","width":512,"height":512},` +
		`{"op":"watermark","watermark_asset_id":"evil"},{"op":"encode","format":"jpeg"}]},` +
		`"notes":"Rotation is not supported."}` + "\n```"}}
	out, err := generate(newGenSvc(m), "image", "square 512 thumbnail with watermark, rotated", "")
	if err != nil {
		t.Fatal(err)
	}
	want := transform.Recipe{Version: 1, Steps: []transform.RecipeStep{
		{Op: "fit", Mode: "cover", Width: 512, Height: 512},
		{Op: "watermark", Opacity: 0.5},
		{Op: "encode", Format: "jpeg", Quality: 85},
	}}
	got, _ := json.Marshal(out.Recipe)
	wantJSON, _ := json.Marshal(want)
	if string(got) != string(wantJSON) {
		t.Fatalf("recipe = %s, want %s", got, wantJSON)
	}
	if out.Notes != "Rotation is not supported." {
		t.Errorf("notes = %q", out.Notes)
	}
	if len(m.systems) != 1 || !strings.Contains(m.systems[0], "The source asset is a image") ||
		strings.Contains(m.systems[0], `"mp4"`) {
		t.Errorf("system prompt should describe the image schema only:\n%s", m.systems[0])
	}
	if !strings.Contains(m.prompts[0], "square 512 thumbnail") {
		t.Errorf("user prompt = %q", m.prompts[0])
	}
}

func TestRecipeGenerate_RetriesWithValidationError(t *testing.T) {
	m := &scriptedModel{answers: []string{
		`{"recipe":{"version":1,"steps":[{"op":"fit","mode":"cover","width":10},{"op":"encode","format":"mp4"}]}}`,
		`{"recipe":{"version":1,"steps":[{"op":"fit","mode":"cover","width":10,"height":10},{"op":"encode","format":"mp4"}]},"notes":""}`,
	}}
	out, err := generate(newGenSvc(m), "video", "tiny square", "")
	if err != nil {
		t.Fatal(err)
	}
	if out.Recipe.Steps[0].Height != 10 {
		t.Fatalf("recipe = %+v", out.Recipe)
	}
	if len(m.prompts) != 2 || !strings.Contains(m.prompts[1], "steps[0].height: required") ||
		!strings.Contains(m.prompts[1], "previous answer was rejected") {
		t.Fatalf("retry prompt should carry the error:\n%s", m.prompts[len(m.prompts)-1])
	}
}

func TestRecipeGenerate_GivesUpAfterSecondInvalidAnswer(t *testing.T) {
	m := &scriptedModel{answers: []string{
		`not json at all`,
		// Valid recipe, but a video output is not reachable from an image.
		`{"recipe":{"version":1,"steps":[{"op":"encode","format":"mp4"}]}}`,
	}}
	_, err := generate(newGenSvc(m), "image", "make a video", "")
	if !errors.Is(err, apperr.ErrInvalidInput) || err.Error() != "ai_recipe_invalid" {
		t.Fatalf("err = %v, want ai_recipe_invalid", err)
	}
	if len(m.prompts) != 2 {
		t.Fatalf("calls = %d, want 2", len(m.prompts))
	}
}

func TestRecipeGenerate_IncludesOnlyValidCurrentRecipe(t *testing.T) {
	answer := `{"recipe":{"version":1,"steps":[{"op":"encode","format":"png"}]}}`
	m := &scriptedModel{answers: []string{answer, answer}}
	svc := newGenSvc(m)

	if _, err := generate(
		svc,
		"image",
		"make it png",
		`{"version":1,"steps":[{"op":"encode","format":"webp"}]}`,
	); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(m.prompts[0], "Current recipe") || !strings.Contains(m.prompts[0], `"webp"`) {
		t.Errorf("prompt should include the current recipe:\n%s", m.prompts[0])
	}

	if _, err := generate(svc, "image", "make it png", `{"version":1,"steps":[{"op":"fit"}]}`); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(m.prompts[1], "Current recipe") {
		t.Errorf("an invalid draft should not be sent:\n%s", m.prompts[1])
	}
}

func TestRecipeGenerate_Errors(t *testing.T) {
	tests := []struct {
		name     string
		model    service.RecipeTextModel
		kind     string
		prompt   string
		wantKind error
		wantMsg  string
	}{
		{"empty prompt", &scriptedModel{}, "image", "  ", apperr.ErrInvalidInput, "prompt_required"},
		{
			"long prompt",
			&scriptedModel{},
			"image",
			strings.Repeat("é", 1001),
			apperr.ErrInvalidInput,
			"prompt_too_long",
		},
		{"bad kind", &scriptedModel{}, "pdf", "x", apperr.ErrInvalidInput, "invalid_source_kind"},
		{"no model", nil, "image", "x", apperr.ErrConflict, "ai_not_configured"},
		{
			"provider not configured", &scriptedModel{err: fmt.Errorf("wrap: %w", ai.ErrNotConfigured)},
			"image", "x", apperr.ErrConflict, "ai_not_configured",
		},
		{
			"provider failure", &scriptedModel{err: errors.New("429 quota")},
			"image", "x", service.ErrRecipeAIUnavailable, "ai_unavailable: 429 quota",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := generate(newGenSvc(tt.model), tt.kind, tt.prompt, "")
			if !errors.Is(err, tt.wantKind) || err.Error() != tt.wantMsg {
				t.Fatalf("err = %v, want %q (%v)", err, tt.wantMsg, tt.wantKind)
			}
		})
	}
}

func TestAIRecipeModel_UsesConfiguredOpenRouter(t *testing.T) {
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"content": `{"recipe":{}}`}}},
		})
	}))
	defer srv.Close()

	keys := func(_ context.Context, _, provider string) (string, ai.KeySource, error) {
		if provider == string(ai.ProviderOpenRouter) {
			return "sk-or-test", ai.SourceWorkspace, nil
		}
		return "", ai.SourceNone, nil
	}
	factory := func(_ ai.ProviderID, key string, src ai.KeySource) (ai.Provider, error) {
		return ai.NewOpenRouterProviderForTest(key, src, "", "", srv.URL), nil
	}
	got, err := service.NewAIRecipeModel(keys, factory).GenerateJSON(context.Background(), "ws_1", "sys", "prompt")
	if err != nil {
		t.Fatal(err)
	}
	if got != `{"recipe":{}}` || gotAuth != "Bearer sk-or-test" {
		t.Fatalf("got %q, auth %q", got, gotAuth)
	}
}

func TestAIRecipeModel_NotConfigured(t *testing.T) {
	// Only ImageRouter has a key, and it cannot generate text.
	keys := func(_ context.Context, _, provider string) (string, ai.KeySource, error) {
		if provider == string(ai.ProviderImageRouter) {
			return "ir-key", ai.SourceEnv, nil
		}
		return "", ai.SourceNone, nil
	}
	_, err := service.NewAIRecipeModel(keys, nil).GenerateJSON(context.Background(), "ws_1", "s", "p")
	if !errors.Is(err, ai.ErrNotConfigured) {
		t.Fatalf("err = %v, want ai.ErrNotConfigured", err)
	}
}
