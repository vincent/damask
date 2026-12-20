package transform

import (
	"image"
	"slices"
	"testing"

	"damask/server/internal/jobspec"
)

func TestOutputFormats_Consistent(t *testing.T) {
	seen := map[string]bool{}
	for _, f := range OutputFormats() {
		t.Run(f.ID, func(t *testing.T) {
			if seen[f.ID] {
				t.Fatalf("duplicate format %q", f.ID)
			}
			seen[f.ID] = true
			if f.Label == "" || f.Mime == "" || f.Ext == "" {
				t.Fatalf("incomplete entry: %+v", f)
			}
			switch f.Kind {
			case FormatKindImage, FormatKindVideo:
				if got := FormatExtension(f.ID); got != f.Ext {
					t.Errorf("FormatExtension(%q) = %q, want %q", f.ID, got, f.Ext)
				}
			case FormatKindAudio:
				if got := AudioExtension(f.ID); got != f.Ext {
					t.Errorf("AudioExtension(%q) = %q, want %q", f.ID, got, f.Ext)
				}
				if got := AudioMimeType(f.ID); got != f.Mime {
					t.Errorf("AudioMimeType(%q) = %q, want %q", f.ID, got, f.Mime)
				}
			default:
				t.Fatalf("unknown kind %q", f.Kind)
			}
			if f.Kind == FormatKindVideo {
				if got := FormatVideoMimeType(f.ID); got != f.Mime {
					t.Errorf("FormatVideoMimeType(%q) = %q, want %q", f.ID, got, f.Mime)
				}
			}
		})
	}
	if len(seen) != len(audioCodecs)+len(imageVideoFormats) {
		t.Fatalf("registry has %d formats, want every audio codec plus image/video formats", len(seen))
	}
}

func TestVariantFormats_ReferenceRegisteredFormatsOfRightKind(t *testing.T) {
	wantKind := map[string]string{
		jobspec.JobTypeImageResize:    FormatKindImage,
		jobspec.JobTypeImageConvert:   FormatKindImage,
		jobspec.JobTypeImageCrop:      FormatKindImage,
		jobspec.JobTypeImageSmartCrop: FormatKindImage,
		jobspec.JobTypeImageWatermark: FormatKindImage,
		jobspec.JobTypeVideoTranscode: FormatKindVideo,
		jobspec.JobTypeVideoWatermark: FormatKindVideo,
		jobspec.JobTypeExtractAudio:   FormatKindAudio,
		jobspec.JobTypeTranscodeAudio: FormatKindAudio,
		jobspec.JobTypeNormalizeAudio: FormatKindAudio,
	}
	ids := VariantFormatIDs()
	if len(ids) != len(wantKind) {
		t.Fatalf("variantFormats has %d types, want %d", len(ids), len(wantKind))
	}
	for typ, formats := range ids {
		t.Run(typ, func(t *testing.T) {
			if len(formats) == 0 {
				t.Fatal("no formats")
			}
			for _, id := range formats {
				f, ok := LookupFormat(id)
				if !ok {
					t.Fatalf("unregistered format %q", id)
				}
				if f.Kind != wantKind[typ] {
					t.Errorf("format %q has kind %q, want %q", id, f.Kind, wantKind[typ])
				}
			}
		})
	}
}

func TestAllowedFormat(t *testing.T) {
	tests := []struct {
		typ, format string
		want        bool
	}{
		{jobspec.JobTypeImageResize, "webp", true},
		{jobspec.JobTypeImageCrop, "tiff", true},
		{jobspec.JobTypeImageConvert, "JPG", true},
		{jobspec.JobTypeImageConvert, " png ", true},
		{jobspec.JobTypeImageConvert, "avif", false},
		{jobspec.JobTypeImageConvert, "", false},
		{jobspec.JobTypeVideoTranscode, "webm", true},
		{jobspec.JobTypeVideoTranscode, "mov", false},
		{jobspec.JobTypeExtractAudio, "opus", true},
		{jobspec.JobTypeExtractAudio, "wav", false},
		{jobspec.JobTypeNormalizeAudio, "opus", false},
		{jobspec.JobTypeCustomFFmpeg, "mp4", false},
	}
	for _, tc := range tests {
		t.Run(tc.typ+"/"+tc.format, func(t *testing.T) {
			if got := AllowedFormat(tc.typ, tc.format); got != tc.want {
				t.Fatalf("AllowedFormat(%q, %q) = %v, want %v", tc.typ, tc.format, got, tc.want)
			}
		})
	}
}

func TestEncodeImage_RegistryFormats(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	for _, f := range OutputFormats() {
		if f.Kind != FormatKindImage {
			continue
		}
		t.Run(f.ID, func(t *testing.T) {
			_, ct, err := encodeImage(img, f.ID, 80)
			if err != nil {
				t.Fatal(err)
			}
			if ct != f.Mime {
				t.Fatalf("content type = %q, want %q", ct, f.Mime)
			}
		})
	}
	// Legacy params stored before validation fall back to JPEG so rebuilds keep working.
	if _, ct, err := encodeImage(img, "avif", 80); err != nil || ct != MimeImageJPEG {
		t.Fatalf("unknown format: ct=%q err=%v, want jpeg fallback", ct, err)
	}
}

func TestVideoResolutionPresets_MatchFilters(t *testing.T) {
	presets := VideoResolutionPresets()
	if len(presets) != len(resolutionPresets) {
		t.Fatalf("ordered list has %d presets, map has %d", len(presets), len(resolutionPresets))
	}
	ids := make([]string, 0, len(presets))
	for _, p := range presets {
		ids = append(ids, p.ID)
		if !ValidVideoResolution(p.ID) || ffmpegResolutionFilters(p.ID) == "" {
			t.Errorf("preset %q has no filter chain", p.ID)
		}
		if p.NominalWidth <= 0 || p.Height <= 0 {
			t.Errorf("preset %q needs nominal width and height: %+v", p.ID, p)
		}
	}
	slices.Sort(ids)
	if len(slices.Compact(ids)) != len(presets) {
		t.Fatal("duplicate preset IDs")
	}
}
