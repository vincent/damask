package api

import "testing"

func TestEmbedInlineSafe(t *testing.T) {
	tests := []struct {
		mime string
		want bool
	}{
		{"image/jpeg", true},
		{"image/webp", true},
		{"IMAGE/PNG", true},
		{"video/mp4", true},
		{"audio/mpeg", true},
		{"image/svg+xml", false},
		{"image/svg+xml; charset=utf-8", false},
		{"text/html", false},
		{"application/xhtml+xml", false},
		{"application/pdf", false},
		{"application/octet-stream", false},
		{"", false},
		{"not a mime", false},
	}
	for _, tt := range tests {
		t.Run(tt.mime, func(t *testing.T) {
			if got := embedInlineSafe(tt.mime); got != tt.want {
				t.Fatalf("embedInlineSafe(%q) = %v, want %v", tt.mime, got, tt.want)
			}
		})
	}
}
