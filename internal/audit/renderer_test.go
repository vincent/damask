package audit

import "testing"

func TestRenderHumanReadable_RecipeEvents(t *testing.T) {
	tests := []struct {
		name      string
		eventType string
		payload   string
		want      string
	}{
		{"created", EventRecipeCreated, `{"v":1,"name":"Thumb","source_kind":"image"}`, `created image recipe "Thumb"`},
		{
			"renamed", EventRecipeUpdated,
			`{"v":1,"name":"Thumbnail","changed":["name","recipe"],"before_name":"Thumb"}`,
			`renamed recipe "Thumb" to "Thumbnail"`,
		},
		{
			"updated", EventRecipeUpdated,
			`{"v":1,"name":"Thumb","changed":["description","recipe"]}`,
			`updated recipe "Thumb" (description, recipe)`,
		},
		{"updated without fields", EventRecipeUpdated, `{"v":1,"name":"Thumb"}`, `updated recipe "Thumb"`},
		{"deleted", EventRecipeDeleted, `{"v":1,"name":"Thumb","source_kind":"image"}`, `deleted recipe "Thumb"`},
		{"bad payload", EventRecipeDeleted, `not json`, "performed recipe_deleted"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := RenderHumanReadable(tt.eventType, tt.payload); got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}
