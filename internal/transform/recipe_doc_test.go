package transform

import (
	"strings"
	"testing"
)

func TestRecipeSchemaDoc(t *testing.T) {
	tests := []struct {
		src     string
		want    []string
		notWant []string
	}{
		{
			src:     FormatKindImage,
			want:    []string{`"fit"`, `"watermark"`, `"encode"`, `"jpeg"`, `"webp"`, "supports quality"},
			notWant: []string{`"trim"`, `"audio"`, `"mp4"`, `"mp3"`, "frame sizes"},
		},
		{
			src: FormatKindVideo,
			want: []string{
				`"fit"`,
				`"trim"`,
				`"audio"`,
				`"watermark"`,
				`"mp4"`,
				`"mp3"`,
				"tiktok: 1080x1920",
				"1080p: 1080 pixels high",
			},
			notWant: []string{`"jpeg"`},
		},
		{
			src:     FormatKindAudio,
			want:    []string{`"trim"`, `"audio"`, `"mp3"`, `"flac" (audio, lossless)`, "-70 to 0"},
			notWant: []string{`"fit"`, `"watermark"`, `"mp4"`},
		},
	}
	for _, tt := range tests {
		t.Run(tt.src, func(t *testing.T) {
			doc := RecipeSchemaDoc(tt.src)
			for _, w := range tt.want {
				if !strings.Contains(doc, w) {
					t.Errorf("doc missing %q:\n%s", w, doc)
				}
			}
			for _, w := range tt.notWant {
				if strings.Contains(doc, w) {
					t.Errorf("doc should not mention %q:\n%s", w, doc)
				}
			}
		})
	}
}
