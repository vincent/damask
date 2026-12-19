package transform

import (
	"slices"
	"strings"

	"damask/server/internal/jobspec"
)

// Format kinds.
const (
	FormatKindImage = "image"
	FormatKindVideo = "video"
	FormatKindAudio = "audio"
)

// FormatTIFF is the tiff output format ID.
const FormatTIFF = "tiff"

// MimeImageTIFF is the tiff MIME type.
const MimeImageTIFF = "image/tiff"

// OutputFormat describes one output format the variant pipeline can encode.
// It is the single source of truth for format IDs, extensions and MIME types,
// and is served to the frontend through the variant capabilities endpoint.
type OutputFormat struct {
	ID              string `json:"id"`
	Label           string `json:"label"`
	Kind            string `json:"kind"`
	Mime            string `json:"mime"`
	Ext             string `json:"ext"`
	Lossless        bool   `json:"lossless"`
	SupportsQuality bool   `json:"supports_quality"`
}

// imageVideoFormats lists image and video output formats in display order.
// Audio formats come from audioCodecs so codec details stay in one table.
var imageVideoFormats = []OutputFormat{
	{ID: FormatJPEG, Label: "JPEG", Kind: FormatKindImage, Mime: MimeImageJPEG, Ext: ".jpg", SupportsQuality: true},
	{ID: FormatPNG, Label: "PNG", Kind: FormatKindImage, Mime: MimeImagePNG, Ext: ".png", Lossless: true},
	// WebP is encoded losslessly (nativewebp BestCompression); quality is ignored.
	{ID: FormatWebP, Label: "WebP", Kind: FormatKindImage, Mime: MimeImageWebP, Ext: ".webp", Lossless: true},
	{ID: FormatTIFF, Label: "TIFF", Kind: FormatKindImage, Mime: MimeImageTIFF, Ext: ".tiff", Lossless: true},
	{ID: FormatMP4, Label: "MP4", Kind: FormatKindVideo, Mime: MimeVideoMP4, Ext: ".mp4"},
	{ID: FormatWebM, Label: "WebM", Kind: FormatKindVideo, Mime: MimeVideoWebM, Ext: ".webm"},
}

// audioFormatOrder is the display order of audio formats.
var audioFormatOrder = []string{
	audioFormatMP3, audioFormatAAC, audioFormatOpus, audioFormatOGG, audioFormatFLAC, audioFormatWAV,
}

var audioFormatLabels = map[string]string{
	audioFormatMP3:  "MP3",
	audioFormatAAC:  "AAC",
	audioFormatOpus: "Opus",
	audioFormatOGG:  "OGG",
	audioFormatFLAC: "FLAC",
	audioFormatWAV:  "WAV",
}

var (
	outputFormats    = buildOutputFormats()
	outputFormatByID = indexOutputFormats(outputFormats)
)

func buildOutputFormats() []OutputFormat {
	out := slices.Clone(imageVideoFormats)
	for _, id := range audioFormatOrder {
		c := audioCodecs[id]
		out = append(out, OutputFormat{
			ID:              id,
			Label:           audioFormatLabels[id],
			Kind:            FormatKindAudio,
			Mime:            c.mimeType,
			Ext:             c.ext,
			Lossless:        c.lossless,
			SupportsQuality: !c.lossless, // bitrate
		})
	}
	return out
}

func indexOutputFormats(fs []OutputFormat) map[string]OutputFormat {
	m := make(map[string]OutputFormat, len(fs))
	for _, f := range fs {
		m[f.ID] = f
	}
	return m
}

var imageFormatIDs = []string{FormatJPEG, FormatPNG, FormatWebP, FormatTIFF}

// variantFormats lists the output formats each variant type accepts in its
// "format" param. Types absent from this map have no format param.
var variantFormats = map[string][]string{
	jobspec.JobTypeImageResize:    imageFormatIDs,
	jobspec.JobTypeImageConvert:   imageFormatIDs,
	jobspec.JobTypeImageCrop:      imageFormatIDs,
	jobspec.JobTypeImageSmartCrop: imageFormatIDs,
	jobspec.JobTypeImageWatermark: imageFormatIDs,
	jobspec.JobTypeVideoTranscode: {FormatMP4, FormatWebM},
	jobspec.JobTypeVideoWatermark: {FormatMP4, FormatWebM},
	jobspec.JobTypeExtractAudio:   {audioFormatAAC, audioFormatMP3, audioFormatOpus, audioFormatFLAC},
	jobspec.JobTypeTranscodeAudio: audioFormatOrder,
	jobspec.JobTypeNormalizeAudio: {
		audioFormatMP3, audioFormatAAC, audioFormatOGG, audioFormatFLAC, audioFormatWAV,
	},
}

// formatAliases maps accepted spellings to canonical format IDs.
var formatAliases = map[string]string{"jpg": FormatJPEG}

// CanonicalFormat lower-cases and trims id and resolves aliases (jpg → jpeg).
func CanonicalFormat(id string) string {
	id = strings.ToLower(strings.TrimSpace(id))
	if a, ok := formatAliases[id]; ok {
		return a
	}
	return id
}

// LookupFormat returns the registry entry for id (aliases accepted).
func LookupFormat(id string) (OutputFormat, bool) {
	f, ok := outputFormatByID[CanonicalFormat(id)]
	return f, ok
}

// OutputFormats returns every registered output format in display order.
func OutputFormats() []OutputFormat {
	return slices.Clone(outputFormats)
}

// HasFormatParam reports whether variantType takes a "format" param.
func HasFormatParam(variantType string) bool {
	_, ok := variantFormats[variantType]
	return ok
}

// AllowedFormat reports whether id is a valid output format for variantType.
func AllowedFormat(variantType, id string) bool {
	return slices.Contains(variantFormats[variantType], CanonicalFormat(id))
}

// VariantFormatIDs returns, for every variant type with a format param, the
// allowed format IDs in display order.
func VariantFormatIDs() map[string][]string {
	out := make(map[string][]string, len(variantFormats))
	for k, v := range variantFormats {
		out[k] = slices.Clone(v)
	}
	return out
}
