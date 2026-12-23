package transform_test

import (
	"bytes"
	"image/png"
	"os/exec"
	"testing"

	"damask/server/internal/transform"
)

func TestSVGThumbnail(t *testing.T) {
	if _, err := exec.LookPath("rsvg-convert"); err != nil {
		t.Skip("rsvg-convert is not installed")
	}
	const svg = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 80 20">
		<path d="M0 0h40v20H0Z" fill="red"/>
	</svg>`
	store := &mockStorage{data: map[string][]byte{"logo.svg": []byte(svg), "bad.svg": []byte("<svg")}}
	thumb := transform.NewThumbnailer(transform.NewTransformer())
	data, ext, err := thumb.GenerateThumbnailData(t.Context(), store, "image/svg+xml", "logo.svg")
	if err != nil {
		t.Fatal(err)
	}
	if ext != ".png" {
		t.Fatalf("expected PNG extension, got %q", ext)
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if size := img.Bounds().Size(); size.X != 400 || size.Y != 100 {
		t.Fatalf("expected 400x100 preview, got %v", size)
	}
	if _, _, _, a := img.At(350, 50).RGBA(); a != 0 {
		t.Error("expected transparent background")
	}
	if r, _, _, _ := img.At(50, 50).RGBA(); r == 0 {
		t.Error("expected visible artwork")
	}
	if _, _, err = thumb.GenerateThumbnailData(t.Context(), store, "image/svg+xml", "bad.svg"); err == nil {
		t.Error("expected malformed SVG to fail")
	}
}

func TestSVGThumbnailWithoutRenderer(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	store := &mockStorage{data: map[string][]byte{"logo.svg": []byte("<svg/>")}}
	thumb := transform.NewThumbnailer(&mockTransformer{})
	data, ext, err := thumb.GenerateThumbnailData(t.Context(), store, "image/svg+xml", "logo.svg")
	if err != nil || data != nil || ext != "" {
		t.Fatalf("expected to skip SVG, got %d bytes, %q, %v", len(data), ext, err)
	}
}
