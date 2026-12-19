package transform

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func makeOddVideoFixture(t *testing.T) string {
	t.Helper()

	src := filepath.Join(t.TempDir(), "odd-source.mkv")
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx,
		"ffmpeg",
		"-y",
		"-f", "lavfi",
		"-i", "color=c=blue:s=321x241:d=0.5:r=12",
		"-c:v", "ffv1",
		src,
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("create odd video fixture: %v\n%s", err, string(out))
	}
	return src
}

func TestVideoWatermark_MP4KeepsOutputWithinSourceBounds(t *testing.T) {
	requireFFmpeg(t)

	src := makeOddVideoFixture(t)
	dst := filepath.Join(t.TempDir(), "watermarked.mp4")

	tr := NewTransformer()
	srcRes, err := tr.VideoExtractResolution(context.Background(), src)
	if err != nil {
		t.Fatalf("source resolution: %v", err)
	}

	err = tr.VideoWatermark(context.Background(), src, dst, bytes.NewReader(testWatermarkPNG(t)), VideoWatermarkParams{
		WatermarkAssetID: "wm_1",
		Opacity:          0.5,
		Format:           "mp4",
	})
	if err != nil {
		t.Fatalf("VideoWatermark: %v", err)
	}
	assertFileWritten(t, dst)

	outRes, err := tr.VideoExtractResolution(context.Background(), dst)
	if err != nil {
		t.Fatalf("output resolution: %v", err)
	}
	if outRes.Width > srcRes.Width || outRes.Height > srcRes.Height {
		t.Fatalf(
			"output resolution %dx%d exceeds source %dx%d",
			outRes.Width,
			outRes.Height,
			srcRes.Width,
			srcRes.Height,
		)
	}
	if outRes.Width%2 != 0 || outRes.Height%2 != 0 {
		t.Fatalf("expected even output dimensions for mp4, got %dx%d", outRes.Width, outRes.Height)
	}
}

func TestVideoWatermark_WEBMPreservesSourceResolution(t *testing.T) {
	requireFFmpeg(t)

	src := makeOddVideoFixture(t)
	dst := filepath.Join(t.TempDir(), "watermarked.webm")

	tr := NewTransformer()
	srcRes, err := tr.VideoExtractResolution(context.Background(), src)
	if err != nil {
		t.Fatalf("source resolution: %v", err)
	}

	err = tr.VideoWatermark(context.Background(), src, dst, bytes.NewReader(testWatermarkPNG(t)), VideoWatermarkParams{
		WatermarkAssetID: "wm_1",
		Opacity:          0.5,
		Format:           "webm",
	})
	if err != nil {
		t.Fatalf("VideoWatermark webm: %v", err)
	}
	assertFileWritten(t, dst)

	outRes, err := tr.VideoExtractResolution(context.Background(), dst)
	if err != nil {
		t.Fatalf("output resolution: %v", err)
	}
	if outRes.Width != srcRes.Width || outRes.Height != srcRes.Height {
		t.Fatalf(
			"expected webm output resolution %dx%d, got %dx%d",
			srcRes.Width,
			srcRes.Height,
			outRes.Width,
			outRes.Height,
		)
	}
}

func TestFFmpegResolutionFilters(t *testing.T) {
	tests := []struct {
		res  string
		want string
	}{
		{"", ""},
		{"bogus", ""},
		{"720p", "scale=-2:720"},
		{"tiktok", "scale=1080:1920:force_original_aspect_ratio=decrease,pad=1080:1920:(ow-iw)/2:(oh-ih)/2"},
		{"facebook", "scale=1080:1080:force_original_aspect_ratio=decrease,pad=1080:1080:(ow-iw)/2:(oh-ih)/2"},
	}
	for _, tc := range tests {
		if got := ffmpegResolutionFilters(tc.res); got != tc.want {
			t.Errorf("ffmpegResolutionFilters(%q) = %q, want %q", tc.res, got, tc.want)
		}
	}
}

func TestValidVideoResolution(t *testing.T) {
	for _, ok := range []string{"", "1080p", "720p", "480p", "tiktok", "instagram", "youtube_shorts", "youtube_standard", "linkedin", "facebook"} {
		if !ValidVideoResolution(ok) {
			t.Errorf("ValidVideoResolution(%q) = false, want true", ok)
		}
	}
	for _, bad := range []string{"4k", "TikTok", "bogus"} {
		if ValidVideoResolution(bad) {
			t.Errorf("ValidVideoResolution(%q) = true, want false", bad)
		}
	}
}

func TestVideoTranscode_PresetDimensions(t *testing.T) {
	requireFFmpeg(t)

	src := makeOddVideoFixture(t) // 321x241, landscape ~4:3

	tests := []struct {
		resolution string
		format     string
		wantW      int64
		wantH      int64
	}{
		// Fixed-frame presets always produce exactly the target frame (padded, not stretched).
		{"tiktok", FormatMP4, 1080, 1920},
		{"instagram", FormatMP4, 1080, 1920},
		{"youtube_standard", FormatMP4, 1920, 1080},
		{"facebook", FormatMP4, 1080, 1080},
		{"tiktok", FormatWebM, 1080, 1920},
		// Height presets keep the source aspect ratio (321/241 at 480 high ~ 639.3, rounded to even -> 640).
		{"480p", FormatMP4, 640, 480},
	}
	for _, tc := range tests {
		t.Run(tc.resolution+"_"+tc.format, func(t *testing.T) {
			dst := filepath.Join(t.TempDir(), "out."+tc.format)
			tr := NewTransformer()
			err := tr.VideoTranscode(context.Background(), src, dst, TranscodeParams{
				Format:     tc.format,
				Resolution: tc.resolution,
				StripAudio: true,
			})
			if err != nil {
				t.Fatalf("VideoTranscode: %v", err)
			}
			assertFileWritten(t, dst)

			res, err := tr.VideoExtractResolution(context.Background(), dst)
			if err != nil {
				t.Fatalf("output resolution: %v", err)
			}
			if int64(res.Width) != tc.wantW || int64(res.Height) != tc.wantH {
				t.Fatalf("got %dx%d, want %dx%d", res.Width, res.Height, tc.wantW, tc.wantH)
			}
		})
	}
}

// pixelAt returns the RGB value of the pixel at (x, y) in the first frame of path.
func pixelAt(t *testing.T, path string, x, y int) [3]byte {
	t.Helper()
	out, err := exec.Command("ffmpeg", "-v", "error", "-i", path, "-frames:v", "1",
		"-vf", fmt.Sprintf("format=rgb24,crop=1:1:%d:%d", x, y),
		"-f", "rawvideo", "-").Output()
	if err != nil || len(out) != 3 {
		t.Fatalf("read pixel (%d,%d): err=%v len=%d", x, y, err, len(out))
	}
	return [3]byte{out[0], out[1], out[2]}
}

func TestVideoTranscode_PlatformPresetPadsInsteadOfStretching(t *testing.T) {
	requireFFmpeg(t)

	src := makeOddVideoFixture(t) // solid blue landscape
	dst := filepath.Join(t.TempDir(), "out.mp4")
	err := NewTransformer().VideoTranscode(context.Background(), src, dst, TranscodeParams{
		Format: FormatMP4, Resolution: "tiktok", StripAudio: true,
	})
	if err != nil {
		t.Fatalf("VideoTranscode: %v", err)
	}

	// Landscape in a 1080x1920 frame: content fills the width, bars above and below.
	if top := pixelAt(t, dst, 540, 20); top[0] > 40 || top[1] > 40 || top[2] > 40 {
		t.Errorf("expected black bar at top, got %v", top)
	}
	if mid := pixelAt(t, dst, 540, 960); mid[2] < 150 || mid[0] > 80 {
		t.Errorf("expected blue content in center, got %v", mid)
	}
	if bottom := pixelAt(t, dst, 540, 1900); bottom[0] > 40 || bottom[1] > 40 || bottom[2] > 40 {
		t.Errorf("expected black bar at bottom, got %v", bottom)
	}
}
