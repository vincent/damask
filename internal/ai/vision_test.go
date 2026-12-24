package ai_test

import (
	"testing"

	"damask/server/internal/ai"
)

func TestResolveVisionModel(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		id     string
		want   string
		wantOK bool
	}{
		{"empty uses default", "", ai.DefaultVisionModel, true},
		{"default is curated", ai.DefaultVisionModel, ai.DefaultVisionModel, true},
		{"curated kept", ai.CuratedVisionModels[1].ID, ai.CuratedVisionModels[1].ID, true},
		{"retired maps to default", "google/gemini-2.5-flash", ai.DefaultVisionModel, true},
		{"unknown rejected", "acme/unknown-model", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, ok := ai.ResolveVisionModel(tt.id)
			if got != tt.want || ok != tt.wantOK {
				t.Fatalf("ResolveVisionModel(%q) = %q, %v; want %q, %v", tt.id, got, ok, tt.want, tt.wantOK)
			}
		})
	}
}

func TestCuratedVisionModelsIncludeDefault(t *testing.T) {
	t.Parallel()
	if ai.CuratedVisionModels[0].ID != ai.DefaultVisionModel {
		t.Fatalf("first curated model = %q, want default %q", ai.CuratedVisionModels[0].ID, ai.DefaultVisionModel)
	}
}
