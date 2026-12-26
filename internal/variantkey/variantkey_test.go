package variantkey_test

import (
	"testing"

	"damask/server/internal/variantkey"
)

func TestKey(t *testing.T) {
	a := `{"width":800,"format":"webp"}`
	b := `{"format":"webp","width":800}`
	c := `{"format":"webp","width":1600}`

	tests := []struct {
		name  string
		left  string
		right string
		equal bool
	}{
		{"key order does not matter", variantkey.Key("image_resize", &a), variantkey.Key("image_resize", &b), true},
		{"params differ", variantkey.Key("image_resize", &a), variantkey.Key("image_resize", &c), false},
		{"type differs", variantkey.Key("image_resize", &a), variantkey.Key("image_convert", &a), false},
		{"nil params equals empty", variantkey.Key("manual", nil), variantkey.Key("manual", new(string)), true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if (tt.left == tt.right) != tt.equal {
				t.Fatalf("Key equality = %v, want %v (%q vs %q)", tt.left == tt.right, tt.equal, tt.left, tt.right)
			}
		})
	}
}
