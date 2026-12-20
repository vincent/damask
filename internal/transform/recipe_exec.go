package transform

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/disintegration/imaging"
)

const (
	recipeMediaTimeout         = 30 * time.Minute
	recipeDefaultAudioBitrate  = "192k"
	recipeLoudnormTruePeak     = "-1.5"
	recipeLoudnormLoudnessRng  = "11"
	recipeFilterEvenDimensions = "scale=trunc(iw/2)*2:trunc(ih/2)*2"
)

// ErrRecipeNeedsWatermark is returned when a recipe has a watermark step but
// no watermark image was supplied.
var ErrRecipeNeedsWatermark = errors.New("recipe watermark step needs a watermark image")

// ImageRecipe applies a normalized image recipe to src and returns the
// encoded output. wm is read only when the recipe has a watermark step.
func (t *transformer) ImageRecipe(src, wm io.Reader, r Recipe) ([]byte, string, error) {
	img, err := decodeOriented(src)
	if err != nil {
		return nil, "", fmt.Errorf("decode image: %w", err)
	}
	for _, s := range r.Steps {
		switch s.Op {
		case RecipeOpFit:
			img, err = applyImageFit(img, s)
			if err != nil {
				return nil, "", err
			}
		case RecipeOpWatermark:
			if wm == nil {
				return nil, "", ErrRecipeNeedsWatermark
			}
			dst := imaging.Clone(img)
			overlay, oErr := renderWatermarkOverlay(wm, dst.Bounds(), s.Opacity)
			if oErr != nil {
				return nil, "", oErr
			}
			draw.Draw(dst, dst.Bounds(), overlay, overlay.Bounds().Min, draw.Over)
			img = dst
		case RecipeOpEncode:
			return encodeImage(img, s.Format, s.Quality)
		default:
			return nil, "", fmt.Errorf("recipe op %q does not apply to images", s.Op)
		}
	}
	return nil, "", errors.New("recipe has no encode step")
}

func applyImageFit(img image.Image, s RecipeStep) (image.Image, error) {
	b := img.Bounds()
	g := planFit(b.Dx(), b.Dy(), s)
	scaled := img
	if g.ScaleW != b.Dx() || g.ScaleH != b.Dy() {
		scaled = imaging.Resize(img, g.ScaleW, g.ScaleH, imaging.Lanczos)
	}
	switch {
	case g.Crop:
		return imaging.Crop(scaled, image.Rect(g.CropX, g.CropY, g.CropX+g.OutW, g.CropY+g.OutH)), nil
	case g.Pad:
		bg, err := parseHexColor(s.Background)
		if err != nil {
			return nil, err
		}
		canvas := imaging.New(g.OutW, g.OutH, bg)
		return imaging.Paste(canvas, scaled, image.Pt(g.PadX, g.PadY)), nil
	default:
		return scaled, nil
	}
}

func parseHexColor(s string) (color.NRGBA, error) {
	if !recipeColorRe.MatchString(s) {
		return color.NRGBA{}, fmt.Errorf("invalid color %q", s)
	}
	v, err := strconv.ParseUint(s[1:], 16, 32)
	if err != nil {
		return color.NRGBA{}, fmt.Errorf("invalid color %q: %w", s, err)
	}
	//nolint:mnd,gosec // unpack 0xRRGGBB; each byte fits uint8.
	return color.NRGBA{R: uint8(v >> 16), G: uint8(v >> 8), B: uint8(v), A: 0xff}, nil
}

// MediaRecipe applies a normalized video or audio recipe to the file at
// srcPath and writes the output to dstPath. wm is read only when the recipe
// has a watermark step.
func (t *transformer) MediaRecipe(
	ctx context.Context,
	srcPath, srcMime, dstPath string,
	wm io.Reader,
	r Recipe,
) error {
	if !t.ffmpeg.available() {
		return errFFmpegUnavailable(t.ffmpeg.configuredPath)
	}
	out, ok := r.OutputFormat()
	if !ok {
		return errors.New("recipe has no valid encode step")
	}
	srcKind := SourceKind(srcMime)
	if srcKind != FormatKindVideo && srcKind != FormatKindAudio {
		return fmt.Errorf("media recipe needs a video or audio source, got %q", srcMime)
	}

	ctx, cancel := context.WithTimeout(ctx, recipeMediaTimeout)
	defer cancel()

	var in mediaRecipeInput
	if out.Kind == FormatKindAudio {
		if err := t.requireAudioStream(ctx, srcPath); err != nil {
			return err
		}
	} else {
		if err := t.prepareVideoRecipeInput(ctx, srcPath, wm, r, &in); err != nil {
			return err
		}
		if in.overlayPath != "" {
			defer os.Remove(in.overlayPath)
		}
	}

	args, err := buildMediaRecipeArgs(r, srcPath, dstPath, in)
	if err != nil {
		return err
	}
	if out.Kind == FormatKindVideo {
		args = t.ffmpeg.withVideoDecode(args...)
	}
	var stderr bytes.Buffer
	cmd := t.ffmpeg.commandFFmpeg(ctx, args...)
	cmd.Stderr = &stderr
	if err = cmd.Run(); err != nil {
		return fmt.Errorf("ffmpeg recipe: %w — stderr: %s", err, capStderrTail(stderr.String()))
	}
	return nil
}

// requireAudioStream returns ErrNoAudioStream when srcPath has no audio.
func (t *transformer) requireAudioStream(ctx context.Context, srcPath string) error {
	hasAudio, err := t.probeHasAudio(ctx, srcPath)
	if err != nil {
		return err
	}
	if !hasAudio {
		return ErrNoAudioStream
	}
	return nil
}

// prepareVideoRecipeInput probes the source size when the recipe needs it and
// renders the watermark overlay at the frame size it will be applied to.
func (t *transformer) prepareVideoRecipeInput(
	ctx context.Context,
	srcPath string,
	wm io.Reader,
	r Recipe,
	in *mediaRecipeInput,
) error {
	_, hasFit := r.Step(RecipeOpFit)
	wmStep, hasWM := r.Step(RecipeOpWatermark)
	if !hasFit && !hasWM {
		return nil
	}
	res, err := t.VideoExtractResolution(ctx, srcPath)
	if err != nil {
		return fmt.Errorf("extract resolution: %w", err)
	}
	if res.Width <= 0 || res.Height <= 0 {
		return fmt.Errorf("video has invalid dimensions: %dx%d", res.Width, res.Height)
	}
	in.srcW, in.srcH = int(res.Width), int(res.Height)
	if !hasWM {
		return nil
	}
	if wm == nil {
		return ErrRecipeNeedsWatermark
	}
	_, _, w, h := videoRecipeFilters(r, in.srcW, in.srcH)
	overlay, err := renderWatermarkOverlay(wm, image.Rect(0, 0, w, h), wmStep.Opacity)
	if err != nil {
		return fmt.Errorf("render watermark overlay: %w", err)
	}
	f, err := os.CreateTemp("", "damask-recipe-watermark-*.png")
	if err != nil {
		return fmt.Errorf("create overlay temp: %w", err)
	}
	in.overlayPath = f.Name()
	if err = png.Encode(f, overlay); err != nil {
		_ = f.Close()
		_ = os.Remove(in.overlayPath)
		return fmt.Errorf("encode overlay: %w", err)
	}
	if err = f.Close(); err != nil {
		_ = os.Remove(in.overlayPath)
		return fmt.Errorf("close overlay temp: %w", err)
	}
	return nil
}

// mediaRecipeInput carries the probed facts buildMediaRecipeArgs needs.
type mediaRecipeInput struct {
	srcW, srcH  int    // source frame size; 0 when the recipe has no fit/watermark
	overlayPath string // pre-rendered watermark PNG; "" when no watermark step
}

// buildMediaRecipeArgs compiles a normalized video/audio recipe into ffmpeg
// arguments. It is pure so the compilation can be tested without ffmpeg.
func buildMediaRecipeArgs(r Recipe, srcPath, dstPath string, in mediaRecipeInput) ([]string, error) {
	out, ok := r.OutputFormat()
	if !ok {
		return nil, errors.New("recipe has no valid encode step")
	}
	trim, hasTrim := r.Step(RecipeOpTrim)
	audio, _ := r.Step(RecipeOpAudio)

	args := []string{"-y"}
	if hasTrim && trim.Start > 0 {
		args = append(args, "-ss", formatSeconds(trim.Start))
	}
	args = append(args, "-i", srcPath)

	var (
		outArgs []string
		err     error
	)
	switch out.Kind {
	case FormatKindVideo:
		outArgs, err = videoRecipeOutputArgs(r, out, audio, in)
	case FormatKindAudio:
		outArgs, err = audioRecipeOutputArgs(out, audio)
	default:
		err = fmt.Errorf("media recipe cannot produce %s output", out.Kind)
	}
	if err != nil {
		return nil, err
	}
	args = append(args, outArgs...)

	if hasTrim && trim.Duration > 0 {
		args = append(args, "-t", formatSeconds(trim.Duration))
	}
	return append(args, dstPath), nil
}

// videoRecipeOutputArgs returns the overlay input, filter graph, stream
// mapping and codec args for a video output.
func videoRecipeOutputArgs(r Recipe, out OutputFormat, audio RecipeStep, in mediaRecipeInput) ([]string, error) {
	var args []string
	_, hasWM := r.Step(RecipeOpWatermark)
	if hasWM {
		if in.overlayPath == "" {
			return nil, ErrRecipeNeedsWatermark
		}
		args = append(args, "-loop", "1", "-i", in.overlayPath)
	}
	pre, post, _, _ := videoRecipeFilters(r, in.srcW, in.srcH)
	args = append(args, "-filter_complex", videoRecipeGraph(pre, post, hasWM, out.ID), "-map", "[v]")
	if audio.Strip {
		args = append(args, "-an")
	} else {
		args = append(args, "-map", "0:a?")
		args = append(args, recipeAudioFilterArgs(audio)...)
	}
	args = append(args, videoWatermarkCodecArgs(out.ID, audio.Strip)...)
	if !audio.Strip && audio.Bitrate != "" {
		args = append(args, "-b:a", audio.Bitrate)
	}
	if hasWM {
		args = append(args, "-shortest")
	}
	return args, nil
}

// audioRecipeOutputArgs returns the codec and filter args for an audio output.
func audioRecipeOutputArgs(out OutputFormat, audio RecipeStep) ([]string, error) {
	c, err := codecForFormat(out.ID)
	if err != nil {
		return nil, err
	}
	args := []string{"-vn", ffmpegArgAudioCodec, c.codec}
	if !c.lossless {
		bitrate := audio.Bitrate
		if bitrate == "" {
			bitrate = recipeDefaultAudioBitrate
		}
		args = append(args, "-b:a", bitrate)
	}
	if out.ID == audioFormatOpus {
		args = append(args, "-vbr", "on")
	}
	return append(args, recipeAudioFilterArgs(audio)...), nil
}

// recipeAudioFilterArgs returns -ac/-af args for an audio step (none when absent).
func recipeAudioFilterArgs(a RecipeStep) []string {
	var args []string
	if a.Mono {
		args = append(args, "-ac", "1")
	}
	if a.LoudnessLUFS != 0 {
		// Single-pass loudnorm: cheaper than the two-pass audio_normalize
		// variant and accurate enough for a step inside a larger recipe.
		args = append(args, "-af", fmt.Sprintf("loudnorm=I=%s:TP=%s:LRA=%s",
			formatSeconds(a.LoudnessLUFS), recipeLoudnormTruePeak, recipeLoudnormLoudnessRng))
	}
	return args
}

// videoRecipeFilters returns the filter chains before (pre) and after (post)
// the watermark step, and the frame size the watermark is applied at. With no
// watermark step everything lands in pre.
func videoRecipeFilters(r Recipe, srcW, srcH int) (pre, post string, wmW, wmH int) {
	var before, after []string
	cur := &before
	w, h := srcW, srcH
	wmW, wmH = w, h
	for _, s := range r.Steps {
		switch s.Op {
		case RecipeOpFit:
			g := planFit(w, h, s)
			*cur = append(*cur, fmt.Sprintf("scale=%d:%d", g.ScaleW, g.ScaleH))
			switch {
			case g.Crop:
				*cur = append(*cur, fmt.Sprintf("crop=%d:%d:%d:%d", g.OutW, g.OutH, g.CropX, g.CropY))
			case g.Pad:
				*cur = append(*cur, fmt.Sprintf("pad=%d:%d:%d:%d:color=0x%s",
					g.OutW, g.OutH, g.PadX, g.PadY, strings.TrimPrefix(s.Background, "#")))
			}
			*cur = append(*cur, "setsar=1")
			w, h = g.OutW, g.OutH
		case RecipeOpWatermark:
			wmW, wmH = w, h
			cur = &after
		}
	}
	return strings.Join(before, ","), strings.Join(after, ","), wmW, wmH
}

// videoRecipeGraph assembles the -filter_complex graph, labelling the output [v].
func videoRecipeGraph(pre, post string, watermark bool, format string) string {
	// H.264 and VP9 with 4:2:0 chroma need even dimensions.
	if format == FormatMP4 || format == FormatWebM {
		post = joinFilters(post, recipeFilterEvenDimensions)
	}
	if !watermark {
		return "[0:v]" + orNull(joinFilters(pre, post)) + "[v]"
	}
	return "[0:v]" + orNull(pre) + "[base];[base][1:v]overlay=0:0:shortest=1" +
		prefixComma(post) + "[v]"
}

func joinFilters(a, b string) string {
	switch {
	case a == "":
		return b
	case b == "":
		return a
	default:
		return a + "," + b
	}
}

func orNull(f string) string {
	if f == "" {
		return "null"
	}
	return f
}

func prefixComma(f string) string {
	if f == "" {
		return ""
	}
	return "," + f
}

func formatSeconds(v float64) string {
	return strconv.FormatFloat(v, 'f', -1, 64)
}
