package jobs

import "testing"

func TestBuildProjectContext(t *testing.T) {
	str := func(s string) *string { return &s }

	tests := []struct {
		name        string
		description *string
		guidelines  *string
		want        string
	}{
		{"both nil", nil, nil, ""},
		{"blank", str("  "), str("\n"), ""},
		{"description only", str(" Outdoor gear "), nil, "Project description: Outdoor gear"},
		{"guidelines only", nil, str("Flat style"), "Project guidelines: Flat style"},
		{
			"both",
			str("Outdoor gear"),
			str("Flat style"),
			"Project description: Outdoor gear\nProject guidelines: Flat style",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := buildProjectContext(tt.description, tt.guidelines); got != tt.want {
				t.Fatalf("buildProjectContext() = %q, want %q", got, tt.want)
			}
		})
	}
}
