package transform

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"maps"
	"math"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/disintegration/imaging"
)

func mustParseRecipe(t *testing.T, raw string) Recipe {
	t.Helper()
	r, err := ParseRecipe([]byte(raw))
	if err != nil {
		t.Fatalf("parse %s: %v", raw, err)
	}
	return r
}

func mustNormalize(t *testing.T, raw, mime string) Recipe {
	t.Helper()
	r, err := NormalizeRecipe(mustParseRecipe(t, raw), mime)
	if err != nil {
		t.Fatalf("normalize %s: %v", raw, err)
	}
	return r
}

func TestNormalizeRecipe_Valid(t *testing.T) {
	tests := []struct {
		name, mime, raw, want string
	}{
		{
			name: "image defaults",
			mime: "image/png",
			raw:  `{"version":1,"steps":[{"op":"fit","width":800},{"op":"watermark"},{"op":"encode","format":"JPG"}]}`,
			want: `{"version":1,"steps":[{"op":"fit","mode":"contain","width":800},{"op":"watermark","opacity":0.5},{"op":"encode","format":"jpeg","quality":85}]}`,
		},
		{
			name: "pad default background lowercased",
			mime: "image/jpeg",
			raw:  `{"version":1,"steps":[{"op":"fit","mode":"pad","width":100,"height":50,"background":"#FFAA00"},{"op":"encode","format":"png"}]}`,
			want: `{"version":1,"steps":[{"op":"fit","mode":"pad","width":100,"height":50,"background":"#ffaa00"},{"op":"encode","format":"png"}]}`,
		},
		{
			name: "video full",
			mime: "video/quicktime",
			raw:  `{"version":1,"steps":[{"op":"trim","start":2,"duration":15},{"op":"fit","mode":"pad","width":1080,"height":1920},{"op":"audio","loudness_lufs":-14,"bitrate":"128k"},{"op":"encode","format":"webm"}]}`,
			want: `{"version":1,"steps":[{"op":"trim","start":2,"duration":15},{"op":"fit","mode":"pad","width":1080,"height":1920,"background":"#000000"},{"op":"audio","bitrate":"128k","loudness_lufs":-14},{"op":"encode","format":"webm"}]}`,
		},
		{
			name: "video to audio",
			mime: "video/mp4",
			raw:  `{"version":1,"steps":[{"op":"audio","mono":true},{"op":"encode","format":"mp3"}]}`,
			want: `{"version":1,"steps":[{"op":"audio","mono":true},{"op":"encode","format":"mp3"}]}`,
		},
		{
			name: "audio strip on video",
			mime: "video/mp4",
			raw:  `{"version":1,"steps":[{"op":"audio","strip":true},{"op":"encode","format":"mp4"}]}`,
			want: `{"version":1,"steps":[{"op":"audio","strip":true},{"op":"encode","format":"mp4"}]}`,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := json.Marshal(mustNormalize(t, tc.raw, tc.mime))
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != tc.want {
				t.Fatalf("got  %s\nwant %s", got, tc.want)
			}
		})
	}
}

func TestNormalizeRecipe_Idempotent(t *testing.T) {
	first := mustNormalize(t,
		`{"version":1,"steps":[{"op":"fit","mode":"cover","width":10,"height":10},{"op":"encode","format":"webp"}]}`,
		"image/png")
	b, _ := json.Marshal(first)
	second := mustNormalize(t, string(b), "image/png")
	b2, _ := json.Marshal(second)
	if !bytes.Equal(b, b2) {
		t.Fatalf("not idempotent:\n%s\n%s", b, b2)
	}
}

func TestNormalizeRecipe_Errors(t *testing.T) {
	const enc = `{"op":"encode","format":"png"}`
	tests := []struct {
		name, mime, raw, wantField, wantCode string
	}{
		{"wrong version", "image/png", `{"version":2,"steps":[` + enc + `]}`, "version", "unsupported_version"},
		{"document source", "application/pdf", `{"version":1,"steps":[` + enc + `]}`, "", "unsupported_source"},
		{"no steps", "image/png", `{"version":1,"steps":[]}`, "steps", "required"},
		{
			"encode not last",
			"image/png",
			`{"version":1,"steps":[` + enc + `,{"op":"fit","width":1}]}`,
			"steps[1].op",
			"encode_must_be_last",
		},
		{
			"unknown format",
			"image/png",
			`{"version":1,"steps":[{"op":"encode","format":"avif"}]}`,
			"steps[0].format",
			"invalid_format",
		},
		{
			"image to video",
			"image/png",
			`{"version":1,"steps":[{"op":"encode","format":"mp4"}]}`,
			"steps[0].format",
			"incompatible_format",
		},
		{
			"audio to video",
			"audio/mpeg",
			`{"version":1,"steps":[{"op":"encode","format":"mp4"}]}`,
			"steps[0].format",
			"incompatible_format",
		},
		{"unknown op", "image/png", `{"version":1,"steps":[{"op":"blur"},` + enc + `]}`, "steps[0].op", "unknown_op"},
		{
			"duplicate op",
			"image/png",
			`{"version":1,"steps":[{"op":"fit","width":1},{"op":"fit","width":2},` + enc + `]}`,
			"steps[1].op",
			"duplicate_op",
		},
		{
			"trim on image",
			"image/png",
			`{"version":1,"steps":[{"op":"trim","duration":1},` + enc + `]}`,
			"steps[0].op",
			"op_not_supported_for_output",
		},
		{
			"fit on audio out",
			"video/mp4",
			`{"version":1,"steps":[{"op":"fit","width":1},{"op":"encode","format":"mp3"}]}`,
			"steps[0].op",
			"op_not_supported_for_output",
		},
		{"fit no size", "image/png", `{"version":1,"steps":[{"op":"fit"},` + enc + `]}`, "steps[0].width", "required"},
		{
			"cover needs height",
			"image/png",
			`{"version":1,"steps":[{"op":"fit","mode":"cover","width":5},` + enc + `]}`,
			"steps[0].height",
			"required",
		},
		{
			"bad mode",
			"image/png",
			`{"version":1,"steps":[{"op":"fit","mode":"stretch","width":5},` + enc + `]}`,
			"steps[0].mode",
			"invalid_mode",
		},
		{
			"too big",
			"image/png",
			`{"version":1,"steps":[{"op":"fit","width":9000},` + enc + `]}`,
			"steps[0].width",
			"out_of_range",
		},
		{
			"bad color",
			"image/png",
			`{"version":1,"steps":[{"op":"fit","mode":"pad","width":5,"height":5,"background":"red"},` + enc + `]}`,
			"steps[0].background",
			"invalid_color",
		},
		{
			"background on contain",
			"image/png",
			`{"version":1,"steps":[{"op":"fit","width":5,"background":"#000000"},` + enc + `]}`,
			"steps[0].background",
			"field_not_allowed",
		},
		{
			"stray field",
			"image/png",
			`{"version":1,"steps":[{"op":"fit","width":5,"duration":3},` + enc + `]}`,
			"steps[0].duration",
			"field_not_allowed",
		},
		{
			"empty trim",
			"video/mp4",
			`{"version":1,"steps":[{"op":"trim"},{"op":"encode","format":"mp4"}]}`,
			"steps[0].duration",
			"required",
		},
		{
			"negative start",
			"video/mp4",
			`{"version":1,"steps":[{"op":"trim","start":-1},{"op":"encode","format":"mp4"}]}`,
			"steps[0].start",
			"out_of_range",
		},
		{
			"opacity > 1",
			"image/png",
			`{"version":1,"steps":[{"op":"watermark","opacity":2},` + enc + `]}`,
			"steps[0].opacity",
			"out_of_range",
		},
		{
			"strip on audio out",
			"audio/mpeg",
			`{"version":1,"steps":[{"op":"audio","strip":true},{"op":"encode","format":"mp3"}]}`,
			"steps[0].strip",
			"field_not_allowed",
		},
		{
			"strip with mono",
			"video/mp4",
			`{"version":1,"steps":[{"op":"audio","strip":true,"mono":true},{"op":"encode","format":"mp4"}]}`,
			"steps[0].strip",
			"conflicts_with_audio_options",
		},
		{
			"bad bitrate",
			"audio/mpeg",
			`{"version":1,"steps":[{"op":"audio","bitrate":"500k"},{"op":"encode","format":"mp3"}]}`,
			"steps[0].bitrate",
			"invalid_bitrate",
		},
		{
			"bitrate on lossless",
			"audio/mpeg",
			`{"version":1,"steps":[{"op":"audio","bitrate":"128k"},{"op":"encode","format":"flac"}]}`,
			"steps[0].bitrate",
			"not_supported_for_lossless",
		},
		{
			"lufs range",
			"audio/mpeg",
			`{"version":1,"steps":[{"op":"audio","loudness_lufs":5},{"op":"encode","format":"mp3"}]}`,
			"steps[0].loudness_lufs",
			"out_of_range",
		},
		{
			"empty audio",
			"audio/mpeg",
			`{"version":1,"steps":[{"op":"audio"},{"op":"encode","format":"mp3"}]}`,
			"steps[0]",
			"empty_step",
		},
		{
			"quality on png",
			"image/png",
			`{"version":1,"steps":[{"op":"encode","format":"png","quality":80}]}`,
			"steps[0].quality",
			"not_supported_for_format",
		},
		{
			"quality range",
			"image/png",
			`{"version":1,"steps":[{"op":"encode","format":"jpeg","quality":101}]}`,
			"steps[0].quality",
			"out_of_range",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := NormalizeRecipe(mustParseRecipe(t, tc.raw), tc.mime)
			var re *RecipeError
			if !errors.As(err, &re) {
				t.Fatalf("want RecipeError, got %v", err)
			}
			if re.Field != tc.wantField || re.Code != tc.wantCode {
				t.Fatalf("got %s/%s, want %s/%s", re.Field, re.Code, tc.wantField, tc.wantCode)
			}
		})
	}
}

func TestParseRecipe_RejectsUnknownFieldsAndJunk(t *testing.T) {
	for _, raw := range []string{
		`{"version":1,"steps":[{"op":"fit","width":1,"stretch":true}]}`,
		`{"version":1,"steps":[],"extra":1}`,
		`[]`,
		`not json`,
	} {
		var re *RecipeError
		if _, err := ParseRecipe([]byte(raw)); !errors.As(err, &re) || re.Code != "malformed" {
			t.Errorf("ParseRecipe(%s) = %v, want malformed", raw, err)
		}
	}
}

func TestPlanFit(t *testing.T) {
	tests := []struct {
		name       string
		srcW, srcH int
		step       RecipeStep
		want       fitGeometry
	}{
		{
			"contain downscale", 400, 200, RecipeStep{Mode: FitContain, Width: 100, Height: 100},
			fitGeometry{ScaleW: 100, ScaleH: 50, OutW: 100, OutH: 50},
		},
		{
			"contain width only", 400, 200, RecipeStep{Mode: FitContain, Width: 200},
			fitGeometry{ScaleW: 200, ScaleH: 100, OutW: 200, OutH: 100},
		},
		{
			"contain never upscales", 40, 20, RecipeStep{Mode: FitContain, Width: 100, Height: 100},
			fitGeometry{ScaleW: 40, ScaleH: 20, OutW: 40, OutH: 20},
		},
		{
			"cover crops centered", 400, 200, RecipeStep{Mode: FitCover, Width: 100, Height: 100},
			fitGeometry{ScaleW: 200, ScaleH: 100, CropX: 50, OutW: 100, OutH: 100, Crop: true},
		},
		{
			"cover upscales", 40, 20, RecipeStep{Mode: FitCover, Width: 100, Height: 100},
			fitGeometry{ScaleW: 200, ScaleH: 100, CropX: 50, OutW: 100, OutH: 100, Crop: true},
		},
		{
			"pad landscape into portrait", 1920, 1080, RecipeStep{Mode: FitPad, Width: 1080, Height: 1920},
			fitGeometry{ScaleW: 1080, ScaleH: 608, PadY: 656, OutW: 1080, OutH: 1920, Pad: true},
		},
		{
			"pad exact", 100, 50, RecipeStep{Mode: FitPad, Width: 100, Height: 50},
			fitGeometry{ScaleW: 100, ScaleH: 50, OutW: 100, OutH: 50, Pad: true},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := planFit(tc.srcW, tc.srcH, tc.step); got != tc.want {
				t.Fatalf("got %+v\nwant %+v", got, tc.want)
			}
		})
	}
}

func pngReader(t *testing.T, img image.Image) *bytes.Reader {
	t.Helper()
	return bytes.NewReader(encodePNG(t, img))
}

func decodeOutput(t *testing.T, data []byte) image.Image {
	t.Helper()
	img, err := imaging.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("decode output: %v", err)
	}
	return img
}

func TestImageRecipe(t *testing.T) {
	white := imaging.New(400, 200, color.NRGBA{255, 255, 255, 255})
	tr := &transformer{}

	t.Run("pad keeps aspect and fills background", func(t *testing.T) {
		r := mustNormalize(
			t,
			`{"version":1,"steps":[{"op":"fit","mode":"pad","width":100,"height":100,"background":"#ff0000"},{"op":"encode","format":"png"}]}`,
			"image/png",
		)
		data, ct, err := tr.ImageRecipe(pngReader(t, white), nil, r)
		if err != nil {
			t.Fatal(err)
		}
		if ct != MimeImagePNG {
			t.Fatalf("content type %q", ct)
		}
		out := decodeOutput(t, data)
		if b := out.Bounds(); b.Dx() != 100 || b.Dy() != 100 {
			t.Fatalf("size %v, want 100x100", b)
		}
		if r, g, b, _ := out.At(50, 5).RGBA(); r>>8 != 255 || g != 0 || b != 0 {
			t.Fatalf("top band should be red padding, got %d,%d,%d", r>>8, g>>8, b>>8)
		}
		if r, g, b, _ := out.At(50, 50).RGBA(); r>>8 != 255 || g>>8 != 255 || b>>8 != 255 {
			t.Fatalf("center should be the white source, got %d,%d,%d", r>>8, g>>8, b>>8)
		}
	})

	t.Run("cover fills exact frame as webp", func(t *testing.T) {
		r := mustNormalize(
			t,
			`{"version":1,"steps":[{"op":"fit","mode":"cover","width":60,"height":90},{"op":"encode","format":"webp"}]}`,
			"image/png",
		)
		data, ct, err := tr.ImageRecipe(pngReader(t, white), nil, r)
		if err != nil {
			t.Fatal(err)
		}
		if ct != MimeImageWebP {
			t.Fatalf("content type %q", ct)
		}
		if b := decodeOutput(t, data).Bounds(); b.Dx() != 60 || b.Dy() != 90 {
			t.Fatalf("size %v, want 60x90", b)
		}
	})

	t.Run("watermark is applied", func(t *testing.T) {
		black := imaging.New(10, 10, color.NRGBA{0, 0, 0, 255})
		r := mustNormalize(t,
			`{"version":1,"steps":[{"op":"watermark","opacity":1},{"op":"encode","format":"png"}]}`,
			"image/png")
		data, _, err := tr.ImageRecipe(pngReader(t, white), pngReader(t, black), r)
		if err != nil {
			t.Fatal(err)
		}
		if r, _, _, _ := decodeOutput(t, data).At(5, 5).RGBA(); r != 0 {
			t.Fatalf("expected opaque black watermark tile, got red=%d", r>>8)
		}
	})

	t.Run("watermark without image errors", func(t *testing.T) {
		r := mustNormalize(t, `{"version":1,"steps":[{"op":"watermark"},{"op":"encode","format":"png"}]}`, "image/png")
		if _, _, err := tr.ImageRecipe(pngReader(t, white), nil, r); !errors.Is(err, ErrRecipeNeedsWatermark) {
			t.Fatalf("got %v, want ErrRecipeNeedsWatermark", err)
		}
	})
}

func TestBuildMediaRecipeArgs(t *testing.T) {
	tests := []struct {
		name string
		mime string
		raw  string
		in   mediaRecipeInput
		want string
	}{
		{
			name: "video pad trim loudness webm",
			mime: "video/mp4",
			raw:  `{"version":1,"steps":[{"op":"trim","start":1.5,"duration":10},{"op":"fit","mode":"pad","width":1080,"height":1920},{"op":"audio","loudness_lufs":-14,"bitrate":"128k"},{"op":"encode","format":"webm"}]}`,
			in:   mediaRecipeInput{srcW: 1920, srcH: 1080},
			want: "-y -ss 1.5 -i SRC " +
				"-filter_complex [0:v]scale=1080:608,pad=1080:1920:0:656:color=0x000000,setsar=1,scale=trunc(iw/2)*2:trunc(ih/2)*2[v] -map [v] " +
				"-map 0:a? -af loudnorm=I=-14:TP=-1.5:LRA=11 -c:v libvpx-vp9 -c:a libopus -b:a 128k -t 10 DST",
		},
		{
			name: "video watermark before fit, audio stripped",
			mime: "video/mp4",
			raw:  `{"version":1,"steps":[{"op":"watermark"},{"op":"fit","mode":"cover","width":100,"height":100},{"op":"audio","strip":true},{"op":"encode","format":"mp4"}]}`,
			in:   mediaRecipeInput{srcW: 400, srcH: 200, overlayPath: "WM"},
			want: "-y -i SRC -loop 1 -i WM " +
				"-filter_complex [0:v]null[base];[base][1:v]overlay=0:0:shortest=1,scale=200:100,crop=100:100:50:0,setsar=1,scale=trunc(iw/2)*2:trunc(ih/2)*2[v] -map [v] " +
				"-an -c:v libx264 -movflags +faststart -preset fast -shortest DST",
		},
		{
			name: "video to mono mp3 with default bitrate",
			mime: "video/mp4",
			raw:  `{"version":1,"steps":[{"op":"trim","duration":30},{"op":"audio","mono":true},{"op":"encode","format":"mp3"}]}`,
			want: "-y -i SRC -vn -c:a libmp3lame -b:a 192k -ac 1 -t 30 DST",
		},
		{
			name: "audio to lossless flac",
			mime: "audio/wav",
			raw:  `{"version":1,"steps":[{"op":"encode","format":"flac"}]}`,
			want: "-y -i SRC -vn -c:a flac DST",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := mustNormalize(t, tc.raw, tc.mime)
			args, err := buildMediaRecipeArgs(r, "SRC", "DST", tc.in)
			if err != nil {
				t.Fatal(err)
			}
			if got := strings.Join(args, " "); got != tc.want {
				t.Fatalf("got  %s\nwant %s", got, tc.want)
			}
		})
	}
}

func TestVideoRecipeFilters_WatermarkSizedToFrame(t *testing.T) {
	r := mustNormalize(
		t,
		`{"version":1,"steps":[{"op":"fit","mode":"pad","width":1080,"height":1920},{"op":"watermark"},{"op":"encode","format":"mp4"}]}`,
		"video/mp4",
	)
	pre, post, w, h := videoRecipeFilters(r, 1920, 1080)
	if w != 1080 || h != 1920 {
		t.Fatalf("watermark frame %dx%d, want 1080x1920", w, h)
	}
	if !strings.HasPrefix(pre, "scale=1080:608,pad=") || post != "" {
		t.Fatalf("unexpected chains pre=%q post=%q", pre, post)
	}
}

func TestBuildMediaRecipeArgs_WatermarkNeedsOverlay(t *testing.T) {
	r := mustNormalize(t, `{"version":1,"steps":[{"op":"watermark"},{"op":"encode","format":"mp4"}]}`, "video/mp4")
	if _, err := buildMediaRecipeArgs(r, "SRC", "DST", mediaRecipeInput{}); !errors.Is(err, ErrRecipeNeedsWatermark) {
		t.Fatalf("got %v, want ErrRecipeNeedsWatermark", err)
	}
}

// TestMediaRecipe_FFmpeg runs real ffmpeg; skipped when it is not installed.
func TestMediaRecipe_FFmpeg(t *testing.T) {
	requireFFmpeg(t)
	src := makeOddVideoFixture(t) // 321x241
	tr := NewTransformer()

	t.Run("pad to portrait webm", func(t *testing.T) {
		r := mustNormalize(
			t,
			`{"version":1,"steps":[{"op":"trim","duration":1},{"op":"fit","mode":"pad","width":360,"height":640},{"op":"audio","strip":true},{"op":"encode","format":"webm"}]}`,
			"video/mp4",
		)
		dst := filepath.Join(t.TempDir(), "out.webm")
		if err := tr.MediaRecipe(context.Background(), src, "video/mp4", dst, nil, r); err != nil {
			t.Fatalf("MediaRecipe: %v", err)
		}
		res, err := tr.VideoExtractResolution(context.Background(), dst)
		if err != nil {
			t.Fatal(err)
		}
		if res.Width != 360 || res.Height != 640 {
			t.Fatalf("got %dx%d, want 360x640", res.Width, res.Height)
		}
	})

	t.Run("watermark after cover", func(t *testing.T) {
		wm := imaging.New(8, 8, color.NRGBA{255, 0, 0, 255})
		r := mustNormalize(
			t,
			`{"version":1,"steps":[{"op":"fit","mode":"cover","width":100,"height":100},{"op":"watermark","opacity":1},{"op":"encode","format":"mp4"}]}`,
			"video/mp4",
		)
		dst := filepath.Join(t.TempDir(), "out.mp4")
		if err := tr.MediaRecipe(context.Background(), src, "video/mp4", dst, pngReader(t, wm), r); err != nil {
			t.Fatalf("MediaRecipe: %v", err)
		}
		if px := pixelAt(t, dst, 4, 4); px[0] < 200 || px[1] > 60 {
			t.Fatalf("expected red watermark, got %v", px)
		}
	})
}

func TestIsAllowedAudioBitrate(t *testing.T) {
	for _, b := range allowedAudioBitrates {
		if !IsAllowedAudioBitrate(b) {
			t.Errorf("%s should be allowed", b)
		}
	}
	if IsAllowedAudioBitrate("500k") || slices.Contains(allowedAudioBitrates, "") {
		t.Error("unexpected bitrate accepted")
	}
}

// probeOutput returns codec names keyed by stream type, and the duration.
func probeOutput(t *testing.T, path string) (map[string]string, float64) {
	t.Helper()
	out, err := exec.Command("ffprobe", "-v", "error",
		"-show_entries", "stream=codec_type,codec_name:format=duration",
		"-of", "json", path).Output()
	if err != nil {
		t.Fatalf("ffprobe %s: %v", path, err)
	}
	var probe struct {
		Streams []struct {
			CodecType string `json:"codec_type"`
			CodecName string `json:"codec_name"`
		} `json:"streams"`
		Format struct {
			Duration string `json:"duration"`
		} `json:"format"`
	}
	if err = json.Unmarshal(out, &probe); err != nil {
		t.Fatalf("decode ffprobe output: %v", err)
	}
	codecs := map[string]string{}
	for _, s := range probe.Streams {
		codecs[s.CodecType] = s.CodecName
	}
	dur, _ := strconv.ParseFloat(probe.Format.Duration, 64)
	return codecs, dur
}

// TestMediaRecipe_FFmpegAudioPaths runs real ffmpeg; skipped when it is not installed.
func TestMediaRecipe_FFmpegAudioPaths(t *testing.T) {
	requireFFmpeg(t)
	tr := NewTransformer()
	const (
		videoWithAudio = "testdata/sample_video_with_audio.mp4" // 160x120 h264+aac, 3s
		videoNoAudio   = "testdata/sample_video_no_audio.mp4"
		wav            = "testdata/sample_audio_quiet.wav"
	)

	tests := []struct {
		name, src, mime, recipe, ext string
		wantCodecs                   map[string]string
		wantDur                      float64 // 0 = don't check
	}{
		{
			name: "video to trimmed loudness-normalized mp3",
			src:  videoWithAudio, mime: "video/mp4", ext: ".mp3",
			recipe: `{"version":1,"steps":[{"op":"trim","start":1,"duration":1},` +
				`{"op":"audio","mono":true,"bitrate":"128k","loudness_lufs":-14},{"op":"encode","format":"mp3"}]}`,
			wantCodecs: map[string]string{"audio": "mp3"},
			wantDur:    1,
		},
		{
			name: "video to padded webm keeping processed audio",
			src:  videoWithAudio, mime: "video/mp4", ext: ".webm",
			recipe: `{"version":1,"steps":[{"op":"fit","mode":"pad","width":320,"height":320},` +
				`{"op":"audio","bitrate":"96k","loudness_lufs":-16},{"op":"encode","format":"webm"}]}`,
			wantCodecs: map[string]string{"video": "vp9", "audio": "opus"},
			wantDur:    3,
		},
		{
			name: "video without audio stays valid when audio is optional",
			src:  videoNoAudio, mime: "video/mp4", ext: ".mp4",
			recipe:     `{"version":1,"steps":[{"op":"fit","width":80},{"op":"encode","format":"mp4"}]}`,
			wantCodecs: map[string]string{"video": "h264"},
		},
		{
			name: "wav to flac",
			src:  wav, mime: "audio/wav", ext: ".flac",
			recipe:     `{"version":1,"steps":[{"op":"encode","format":"flac"}]}`,
			wantCodecs: map[string]string{"audio": "flac"},
			wantDur:    3,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := mustNormalize(t, tc.recipe, tc.mime)
			dst := filepath.Join(t.TempDir(), "out"+tc.ext)
			if err := tr.MediaRecipe(context.Background(), tc.src, tc.mime, dst, nil, r); err != nil {
				t.Fatalf("MediaRecipe: %v", err)
			}
			codecs, dur := probeOutput(t, dst)
			if !maps.Equal(codecs, tc.wantCodecs) {
				t.Fatalf("streams = %v, want %v", codecs, tc.wantCodecs)
			}
			if tc.wantDur > 0 && math.Abs(dur-tc.wantDur) > 0.25 {
				t.Fatalf("duration = %.3fs, want ~%.1fs", dur, tc.wantDur)
			}
		})
	}

	t.Run("audio output from silent video fails cleanly", func(t *testing.T) {
		r := mustNormalize(t, `{"version":1,"steps":[{"op":"encode","format":"mp3"}]}`, "video/mp4")
		dst := filepath.Join(t.TempDir(), "out.mp3")
		err := tr.MediaRecipe(context.Background(), videoNoAudio, "video/mp4", dst, nil, r)
		if !errors.Is(err, ErrNoAudioStream) {
			t.Fatalf("got %v, want ErrNoAudioStream", err)
		}
	})
}
